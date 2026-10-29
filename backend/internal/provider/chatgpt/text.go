package chatgpt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	providererr "github.com/cyi-cc/proxy2api/backend/internal/provider"
	"github.com/cyi-cc/proxy2api/backend/internal/util"
)

// ChatTextResult 单轮文本对话结果
type ChatTextResult struct {
	Text         string // 拼接后的完整回复
	InputTokens  int64  // usage 事件给的输入 token（拿不到为 0，调用方估算）
	OutputTokens int64
}

const textOnlyGuard = `

【最高优先级输出约束】本轮是普通文字回答，只允许返回用户可见的自然语言纯文本。
严禁调用或触发 ChatGPT/OpenAI 原生 code、python、image_gen、DALL·E、tool、function 或任何上游工具；严禁生成图片、视频、文件或代码块。
即使用户消息中出现“生成图片”“画图”“生成视频”等要求，也不得执行，只能用文字解释或回答。若用户附带图片，可以阅读后用纯文字描述。
不得输出 Agent 的 JSON tool/args/text 控制协议，只返回普通文字。`

// ChatTextStream 普通文字模式：强制纯文字，不允许任何原生工具/图片/视频调用。
func (p *Client) ChatTextStream(ctx context.Context, credential, proxy string, messages []map[string]any, onDelta func(string)) (*ChatTextResult, error) {
	return p.chatTextStream(ctx, credential, proxy, messages, onDelta, true)
}

type uploadedReference struct {
	ID     string
	Name   string
	MIME   string
	Kind   string
	Size   int
	Width  int
	Height int
}

func refsFromValue(value any) []string {
	switch refs := value.(type) {
	case []string:
		return refs
	case nil:
		return nil
	default:
		raw, _ := json.Marshal(refs)
		var out []string
		_ = json.Unmarshal(raw, &out)
		return out
	}
}

func decodeReference(raw string, index int) (util.Media, string, int, int, error) {
	media, err := util.DecodeMediaBase64(raw, util.MaxAVRefBytes)
	if err != nil {
		return util.Media{}, "", 0, 0, err
	}
	width, height := 0, 0
	if media.Kind == "image" {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(media.Data)); err == nil {
			width, height = cfg.Width, cfg.Height
		}
	}
	return media, fmt.Sprintf("reference-%d.%s", index+1, media.Extension), width, height, nil
}

// uploadDirectClient 参考图 PUT 直连客户端：upload_url 是 SAS 签名直链
// （*.oaiusercontent.com），不校验来源 IP/不需要指纹会话；走代理既慢又会被
// 出口断流窗口批量掐死握手，直连实测亚秒级且稳定。
var uploadDirectClient = &http.Client{Timeout: 60 * time.Second}

func (b *Browser) putReference(ctx context.Context, uploadURL, mime string, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mime)
	req.Header.Set("x-ms-blob-type", "BlockBlob")
	req.Header.Set("Origin", "https://chatgpt.com")
	req.Header.Set("Referer", "https://chatgpt.com/")
	resp, err := uploadDirectClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", providererr.ErrTemporary, err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
	if code := resp.StatusCode; code < 200 || code >= 300 {
		return fmt.Errorf("%w: 素材上传 HTTP %d", providererr.ErrTemporary, code)
	}
	return nil
}

func (b *Browser) postUploadStep(ctx context.Context, credential, path string, payload any) error {
	req, err := b.newReq("POST", apiURL(path))
	if err != nil {
		return err
	}
	b.fullHeaders(req, credential, path, map[string]string{"Content-Type": "application/json", "Accept": "*/*"})
	raw, _ := json.Marshal(payload)
	req.SetBodyBytes(raw)
	resp, err := req.SendWithContext(ctx)
	if err != nil {
		return fmt.Errorf("%w: %v", providererr.ErrTemporary, err)
	}
	defer resp.Close()
	if code := resp.StatusCode(); code < 200 || code >= 300 {
		return classifyStatusError(code, short(resp.String(), 300))
	}
	_ = resp.String() // claim/process 使用 SSE，读完后文件状态才稳定
	return nil
}

func (b *Browser) uploadReferences(ctx context.Context, credential string, refs []dto.RefData) ([]uploadedReference, error) {
	out := make([]uploadedReference, 0, len(refs))
	for i, ref := range refs {
		data, mime := ref.Data, ref.MIME
		if mime == "" {
			mime = "image/png"
		}
		width, height := 0, 0
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			width, height = cfg.Width, cfg.Height
		}
		name := fmt.Sprintf("reference-%d.png", i+1)
		item := uploadedReference{Name: name, MIME: mime, Kind: "image", Size: len(data), Width: width, Height: height}
		if false { // 文字流参考图只有 image；视频走独立渠道
			var created struct {
				Status    string `json:"status"`
				UploadURL string `json:"upload_url"`
				FileID    string `json:"file_id"`
			}
			if err := b.JSON(ctx, "POST", apiURL("/backend-api/files"), credential, map[string]any{
				"file_name": name, "file_size": len(data), "use_case": "ace_upload", "timezone_offset_min": -480,
				"reset_rate_limits": false, "supports_direct_azure_multipart": true, "mime_type": mime,
				"entry_surface": "chat_composer", "selection_method": "file_picker", "client_resolved_mime_type": mime,
				"mime_resolution_source": "declared_mime", "store_in_library": true, "library_persistence_mode": "opportunistic",
			}, &created); err != nil {
				return nil, err
			}
			item.ID = created.FileID
			if item.ID == "" || created.UploadURL == "" {
				return nil, errors.New("视频上传未返回 file_id/upload_url")
			}
			if err := providererr.RetryUploadErr(ctx, func() error {
				if err := b.putReference(ctx, created.UploadURL, mime, data); err != nil {
					return err
				}
				return b.postUploadStep(ctx, credential, "/backend-api/files/process_upload_stream", map[string]any{
					"file_id": item.ID, "use_case": "ace_upload", "index_for_retrieval": false, "file_name": name,
					"library_persistence_mode": "opportunistic", "entry_surface": "chat_composer",
					"metadata": map[string]any{"store_in_library": true, "is_temporary_chat": false, "is_project_thread": false},
				})
			}); err != nil {
				return nil, err
			}
		} else {
			var reservation struct {
				Eligible      bool   `json:"eligible"`
				ReservationID string `json:"reservation_id"`
				UploadURL     string `json:"upload_url"`
			}
			if err := b.JSON(ctx, "POST", apiURL("/backend-api/files/upload_reservations"), credential, map[string]any{
				"intended_use_case": "my_files", "entry_surface": "chat_composer", "requires_gizmo_id": false,
				"store_in_library": true, "library_persistence_mode": "opportunistic",
			}, &reservation); err != nil {
				return nil, err
			}
			item.ID = reservation.ReservationID
			if item.ID == "" || reservation.UploadURL == "" {
				return nil, errors.New("素材上传未返回 reservation")
			}
			useCase := "multimodal"
			payload := map[string]any{"file_name": name, "file_size": len(data), "use_case": useCase, "index_for_retrieval": false,
				"store_in_library": true, "library_persistence_mode": "opportunistic", "mime_type": mime, "entry_surface": "chat_composer",
				"metadata": map[string]any{"store_in_library": true, "is_temporary_chat": false, "is_project_thread": false}}
			if width > 0 {
				payload["width"] = width
				payload["height"] = height
			}
			if err := providererr.RetryUploadErr(ctx, func() error {
				if err := b.putReference(ctx, reservation.UploadURL, mime, data); err != nil {
					return err
				}
				return b.postUploadStep(ctx, credential, "/backend-api/files/upload_reservations/"+item.ID+"/claim_and_finish", payload)
			}); err != nil {
				return nil, err
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// ChatTextStream 单轮文本对话（新架构 f/conversation）：
// 握手（双 token）→ f/conversation/prepare（conduit）→ f/conversation SSE。
// SSE v1 语义（对齐 chatgpt2api）：add 事件携带助手消息累积快照，
// patch/append/replace 为增量，delta 用前缀差计算。
func (p *Client) chatTextStream(ctx context.Context, credential, proxy string, messages []map[string]any, onDelta func(string), textOnly bool) (*ChatTextResult, error) {
	b, err := NewBrowserWithProxy(proxy)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	// 参考素材上传走直连会话：上传是账号作用域数据，不占代理带宽；
	// 握手/prepare/提交仍在 b（代理 session，令牌绑出口 IP）。
	bDirect, err := NewBrowserWithProxy("")
	if err != nil {
		return nil, err
	}
	defer bDirect.Close()

	// ChatGPT Web 将历史文本拼成一条 user prompt；当前引用素材先上传为 file，再附到同一消息。
	var sb strings.Builder
	var refs []dto.RefData
	for _, m := range messages {
		content, _ := m["content"].(string)
		switch m["role"] {
		case "system":
			sb.WriteString(content + "\n\n")
		case "user":
			sb.WriteString("用户: " + content + "\n")
			for _, raw := range refsFromValue(m["refs"]) {
				if media, err := util.DecodeMediaBase64(raw, util.MaxAVRefBytes); err == nil {
					refs = append(refs, dto.RefData{Data: media.Data, MIME: media.MIME})
				}
			}
			if images, ok := m["images"].([]string); ok {
				for _, raw := range images {
					if media, err := util.DecodeMediaBase64(raw, util.MaxAVRefBytes); err == nil {
						refs = append(refs, dto.RefData{Data: media.Data, MIME: media.MIME})
					}
				}
			}
		case "assistant":
			sb.WriteString("助手: " + content + "\n")
		}
	}
	if textOnly {
		sb.WriteString(textOnlyGuard)
	}
	sb.WriteString("\n助手: ")
	prompt := sb.String()

	uploaded, err := bDirect.uploadReferences(ctx, credential, refs)
	if err != nil {
		return nil, fmt.Errorf("参考素材上传失败: %w", err)
	}
	content := any(map[string]any{"content_type": "text", "parts": []string{prompt}})
	attachments := make([]map[string]any, 0, len(uploaded))
	mimeTypes := make([]string, 0, len(uploaded))
	if len(uploaded) > 0 {
		parts := make([]any, 0, len(uploaded)+1)
		for _, item := range uploaded {
			if item.Kind == "image" {
				parts = append(parts, map[string]any{"content_type": "image_asset_pointer", "asset_pointer": "sediment://" + item.ID, "size_bytes": item.Size, "width": item.Width, "height": item.Height})
			}
			attachments = append(attachments, map[string]any{"id": item.ID, "size": item.Size, "name": item.Name, "mime_type": item.MIME, "source": "local"})
			mimeTypes = append(mimeTypes, item.MIME)
		}
		parts = append(parts, prompt)
		content = map[string]any{"content_type": "multimodal_text", "parts": parts}
	}

	// 1. 反爬握手（requirements token + proof + turnstile）
	reqs, err := b.getChatRequirements(ctx, credential)
	if err != nil {
		return nil, errors.New("反爬握手失败: " + err.Error())
	}

	// 2. f/conversation/prepare：拿 conduit token
	conduit, err := b.prepareConversation(ctx, credential, reqs, prompt, content, mimeTypes)
	if err != nil {
		return nil, errors.New("会话预备失败: " + err.Error())
	}

	// 3. f/conversation 提交（SSE）
	convPath := "/backend-api/f/conversation"
	submit := map[string]any{
		"action": "next",
		"messages": []map[string]any{{
			"id":          newUUID(),
			"author":      map[string]string{"role": "user"},
			"create_time": float64(time.Now().Unix()),
			"content":     content,
			"metadata":    map[string]any{"attachments": attachments, "serialization_metadata": map[string]any{"custom_symbol_offsets": []any{}}},
		}},
		"parent_message_id":                    "client-created-root",
		"model":                                "auto",
		"client_prepare_state":                 "sent",
		"timezone_offset_min":                  -480,
		"timezone":                             "Asia/Shanghai",
		"conversation_mode":                    map[string]any{"kind": "primary_assistant"},
		"enable_message_followups":             true,
		"system_hints":                         []any{},
		"supports_buffering":                   true,
		"supported_encodings":                  []string{"v1"},
		"client_contextual_info":               map[string]any{"app_name": "chatgpt.com"},
		"paragen_cot_summary_display_override": "allow",
		"force_parallel_switch":                "auto",
	}
	body, _ := json.Marshal(submit)
	req, err := b.newReq("POST", apiURL(convPath))
	if err != nil {
		return nil, err
	}
	hdr := map[string]string{
		"Accept": "text/event-stream",
	}
	if reqs.ProofToken != "" {
		hdr["OpenAI-Sentinel-Proof-Token"] = reqs.ProofToken
	}
	if reqs.TurnstileToken != "" {
		hdr["OpenAI-Sentinel-Turnstile-Token"] = reqs.TurnstileToken
	}
	hdr["X-Conduit-Token"] = conduit
	hdr["X-Oai-Turn-Trace-Id"] = newUUID()
	hdr["Content-Type"] = "application/json"
	hdr["OpenAI-Sentinel-Chat-Requirements-Token"] = reqs.Token
	b.fullHeaders(req, credential, convPath, hdr)
	req.SetBodyBytes(body)
	resp, err := req.SendStreamingWithContext(ctx)
	if err != nil {
		return nil, err
	}
	defer resp.Close()
	if code := resp.StatusCode(); code < 200 || code >= 300 {
		buf := make([]byte, 2048)
		n, _ := resp.Read(buf)
		return nil, classifyStatusError(code, short(string(buf[:n]), 200))
	}

	// 4. SSE 解析（v1 编码，对齐 chatgpt2api 累积语义）：
	//    add 事件带助手消息全量快照；append/replace/裸串为增量；文本取前缀差。
	cur := ""
	sc := bufio.NewScanner(resp)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	curEvent := ""
	// 空流诊断环：留最近若干条原始事件；流结束时若无文本，日志与错误里带上定位上游行为。
	rawTrail := make([]string, 0, 16)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		if len(rawTrail) >= cap(rawTrail) {
			rawTrail = rawTrail[1:]
		}
		rawTrail = append(rawTrail, curEvent+"|"+short(data, 160))
		switch curEvent {
		case "error", "failed", "blocked":
			var evt struct {
				Message string `json:"message"`
				Detail  string `json:"detail"`
			}
			_ = json.Unmarshal([]byte(data), &evt)
			msg := evt.Message
			if msg == "" {
				msg = evt.Detail
			}
			if msg == "" {
				msg = short(data, 200)
			}
			return nil, errors.New("chatgpt: " + msg)
		}
		var evt map[string]any
		if json.Unmarshal([]byte(data), &evt) != nil {
			continue
		}
		next := assistantTextOf(evt, cur)
		next = sanitizeOutputText(next)
		if len(next) > len(cur) && strings.HasPrefix(next, cur) {
			if delta := next[len(cur):]; delta != "" {
				cur = next
				if onDelta != nil {
					onDelta(delta)
				}
			}
		} else if next != cur && next != "" {
			// 非前缀延续（replace/重置）：整段作为增量
			cur = next
			if onDelta != nil {
				onDelta(next)
			}
		}
	}
	if cur == "" {
		log.Printf("chatgpt: 空流原始事件 trail=%s", strings.Join(rawTrail, " ;; "))
		return nil, fmt.Errorf("chatgpt: 流结束但没有文本产出 raw=%s",
			short(strings.Join(rawTrail, " ;; "), 300))
	}
	// 审核拒绝识别（image2api 同款 markers）：终态，不重试不换号
	if detectContentPolicyRejection(cur) {
		return nil, fmt.Errorf("%w: 上游内容审核拒绝", ErrContentPolicy)
	}
	result := &ChatTextResult{Text: cur}
	result.OutputTokens = int64(len([]rune(cur))) / 2
	in := 0
	for _, m := range messages {
		if c, ok := m["content"].(string); ok {
			in += len([]rune(c))
		}
	}
	result.InputTokens = int64(in) / 2
	return result, nil
}

// assistantTextOf 从事件提取当前全量助手文本（对齐 chatgpt2api）：
//   - v.message 为可见助手消息 → parts 拼接；code 消息文本在 content.text 字段
//   - 文本 patch（append/replace）仅当 p 为空或指向 /message/content/parts/*
//     （/message/status 等其他路径不是文本，不得污染）
func assistantTextOf(evt map[string]any, cur string) string {
	for _, candidate := range []any{evt, evt["v"]} {
		m, ok := candidate.(map[string]any)
		if !ok {
			continue
		}
		msg, _ := m["message"].(map[string]any)
		if msg == nil || !isVisibleAssistantMessage(msg) {
			continue
		}
		if text := assistantMessageText(msg); text != "" {
			return text
		}
	}
	return applyTextPatch(evt, cur)
}

// isVisibleAssistantMessage 助手消息是否面向用户可见
// （隐藏上下文/思考节点、定向给工具收件人的消息不算）。
func isVisibleAssistantMessage(msg map[string]any) bool {
	author, _ := msg["author"].(map[string]any)
	if role, _ := author["role"].(string); role != "assistant" {
		return false
	}
	if metadata, _ := msg["metadata"].(map[string]any); metadata != nil {
		if metadata["is_visually_hidden_from_conversation"] == true {
			return false
		}
	}
	if recipient, _ := msg["recipient"].(string); recipient != "" && recipient != "all" {
		return false
	}
	c, _ := msg["content"].(map[string]any)
	if c == nil {
		return false
	}
	switch ct, _ := c["content_type"].(string); ct {
	case "text", "code":
		return true
	}
	return false
}

// assistantMessageText 拼接消息文本：parts 里的字符串；
// code 消息的文本存在 content.text 字段（chatgpt2api 同款回退）。
func assistantMessageText(msg map[string]any) string {
	c, _ := msg["content"].(map[string]any)
	if c == nil {
		return ""
	}
	if parts, ok := c["parts"].([]any); ok {
		var sb strings.Builder
		for _, p := range parts {
			if s, ok := p.(string); ok {
				sb.WriteString(s)
			}
		}
		if sb.Len() > 0 {
			return sb.String()
		}
	}
	if s, _ := c["text"].(string); s != "" {
		return s
	}
	return ""
}

// isTextPatchPath 文本路径：空（顶层）或指向消息内容 parts
func isTextPatchPath(p string) bool {
	return p == "" || p == "/message/content/parts/0" || strings.HasPrefix(p, "/message/content/parts/")
}

func applyTextPatch(evt map[string]any, cur string) string {
	p, _ := evt["p"].(string)
	o, _ := evt["o"].(string)
	v := evt["v"]
	// 非文本路径（如 /message/status）直接忽略，不污染正文
	if !isTextPatchPath(p) {
		return cur
	}
	// patch 操作列表
	if list, ok := v.([]any); ok {
		text := cur
		for _, item := range list {
			if op, ok := item.(map[string]any); ok {
				text = applyPatchOp(op, text)
			}
		}
		return text
	}
	if s, ok := v.(string); ok {
		switch {
		case o == "append":
			return cur + s
		case o == "replace":
			return s
		case o == "" && p == "":
			return cur + s
		}
	}
	return cur
}

func applyPatchOp(op map[string]any, cur string) string {
	p, _ := op["p"].(string)
	if !isTextPatchPath(p) {
		return cur
	}
	o, _ := op["o"].(string)
	v, _ := op["v"].(string)
	switch o {
	case "append":
		return cur + v
	case "replace":
		return v
	}
	return cur
}

// sanitizeOutputText 清洗私有区注解标记（\ue200..\ue201 包裹的引用/链接标记，
// API 客户端无法渲染；简化处理：整段丢弃标记及其内容）。
func sanitizeOutputText(text string) string {
	if !strings.ContainsRune(text, '\ue200') {
		return text
	}
	var sb strings.Builder
	inMarker := false
	for _, r := range text {
		switch r {
		case '\ue200':
			inMarker = true
			continue
		case '\ue201':
			inMarker = false
			continue
		}
		if !inMarker {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// prepareConversation f/conversation/prepare（文字形态：model=auto, hints=[]）→ conduit_token
func (b *Browser) prepareConversation(ctx context.Context, credential string, reqs *chatRequirements, prompt string, content any, mimeTypes []string) (string, error) {
	path := "/backend-api/f/conversation/prepare"
	payload := map[string]any{
		"action":                  "next",
		"fork_from_shared_post":   false,
		"parent_message_id":       "client-created-root",
		"model":                   "auto",
		"client_prepare_state":    "success",
		"client_prepare_dispatch": "immediate",
		"client_prepare_source":   "context_change",
		"timezone_offset_min":     -480,
		"timezone":                "Asia/Shanghai",
		"conversation_mode":       map[string]any{"kind": "primary_assistant"},
		"system_hints":            []any{},
		"partial_query": map[string]any{
			"id":      newUUID(),
			"author":  map[string]string{"role": "user"},
			"content": content,
		},
		"supports_buffering":     true,
		"supported_encodings":    []string{"v1"},
		"client_contextual_info": map[string]any{"app_name": "chatgpt.com"},
	}
	if len(mimeTypes) > 0 {
		payload["attachment_mime_types"] = mimeTypes
	}
	hdr := map[string]string{
		"Content-Type": "application/json",
		"Accept":       "*/*",
		"OpenAI-Sentinel-Chat-Requirements-Token": reqs.Token,
	}
	if reqs.ProofToken != "" {
		hdr["OpenAI-Sentinel-Proof-Token"] = reqs.ProofToken
	}
	if reqs.TurnstileToken != "" {
		hdr["OpenAI-Sentinel-Turnstile-Token"] = reqs.TurnstileToken
	}
	req, err := b.newReq("POST", apiURL(path))
	if err != nil {
		return "", err
	}
	b.fullHeaders(req, credential, path, hdr)
	bs, _ := json.Marshal(payload)
	req.SetBodyBytes(bs)
	resp, err := req.SendWithContext(ctx)
	if err != nil {
		return "", err
	}
	defer resp.Close()
	if code := resp.StatusCode(); code < 200 || code >= 300 {
		return "", classifyStatusError(code, short(resp.String(), 200))
	}
	var out struct {
		ConduitToken string `json:"conduit_token"`
	}
	if err := json.Unmarshal(resp.Body(), &out); err != nil {
		return "", err
	}
	if out.ConduitToken == "" {
		return "", errors.New("prepare 未返回 conduit_token")
	}
	return out.ConduitToken, nil
}
