package chatgpt

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cyi-cc/proxy2api/backend/internal/browser"

	"github.com/cyi-cc/proxy2api/backend/internal/dto"
)

// Package chatgpt 对接 chatgpt.com/backend-api 渠道（纯 provider，不依赖 service/store），
// 生图链路完整对齐 image2api：
//   配额 init（fail-fast）→ sentinel 握手 → f/conversation/prepare（picture_v2 conduit）→
//   f/conversation SSE 提交（含 @创建图片 生态提及）→ 轮询 conversation 拿 file/sediment →
//   files/download 拿产物 URL → URL 型结果交执行器（创作台转存 RustFS / v1 走代理）。
// 文字链路见 text.go（f/conversation 新架构）。HTTP 层用 tls-client Chrome 指纹。

const chatgptBase = "https://chatgpt.com/backend-api"

// 哨兵错误：执行器据此分流账号处置（限额 vs 号死 vs 审核）
var (
	// ErrLimited 上游额度耗尽/429：账号标 limited 关调用，定时器探测恢复
	ErrLimited = errors.New("account rate limited")
	// ErrAuth 凭据失效（401/403）：账号标 failed 关调用（号死，不自动恢复）
	ErrAuth = errors.New("credential invalid")
	// ErrContentPolicy 内容审核拒绝：终态且不可重试——同提示词在任何号上都会被拒，
	// 调用方必须快速失败而不是轮询或换号（image2api 同款语义）
	ErrContentPolicy = errors.New("content policy rejection")
	// ErrTemporaryUpstream 上游瞬断（网络/5xx）：值得同号重试或换号
	ErrTemporaryUpstream = errors.New("upstream temporary error")
)

// httpStatusError 带 HTTP 状态码的错误，供 errors.Is/As 分类
type httpStatusError struct {
	Code int
	Body string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.Code, e.Body)
}

// looksLikeCloudflareBlock 判断 403/503 是不是 Cloudflare 拦截页（出口 IP 被风控），
// 而不是 OpenAI 对凭据的拒绝。两者处置完全不同：前者换出口就好（账号无辜），
// 后者才是账号判死。此前一律按 401 判死，批量冤杀过整池号。
func looksLikeCloudflareBlock(body string) bool {
	lower := strings.ToLower(body)
	// 实测 chatgpt.com 被拦时的正文："Unable to load site / Please try again
	// later. If you are using a VPN, try turning it off. / [IP:… | Ray ID:…]"
	for _, marker := range []string{
		"unable to load site", "ray id", "using a vpn",
		"cloudflare", "cf-error", "cf-ray", "attention required",
		"just a moment", "enable javascript and cookies", "you have been blocked",
		"error 1020", "error code 1020",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// classifyStatusError 401 → ErrAuth（凭据失效）；403 分两种：Cloudflare 拦截页
// 是出口问题（ErrTemporaryUpstream，换出口重试、不判死），其余才算凭据问题；
// 429 → ErrLimited；其他原样返回。
func classifyStatusError(code int, body string) error {
	switch {
	case code == 401:
		return fmt.Errorf("%w: HTTP %d %s", ErrAuth, code, short(body, 160))
	case code == 403:
		if looksLikeCloudflareBlock(body) {
			return fmt.Errorf("%w: 出口被 Cloudflare 拦截 HTTP %d %s", ErrTemporaryUpstream, code, short(body, 160))
		}
		// 带上响应体片段：判死前必须能看清是谁拒的（此前只留状态码，
		// 分不清"账号被拒"还是"出口被拦"，批量冤杀过整池号）。
		return fmt.Errorf("%w: HTTP %d %s", ErrAuth, code, short(body, 160))
	case code == 429:
		return fmt.Errorf("%w: HTTP %d %s", ErrLimited, code, short(body, 160))
	default:
		return &httpStatusError{Code: code, Body: body}
	}
}

// Client ChatGPT 渠道生成器
type Client struct{}

// imageModelSlug 对外模型代号 → 上游 slug（对齐 chatgpt2api：gpt-image-2 钉死
// gpt-5-3，2.5 及其余交给 auto）。CHATGPT_IMAGE_SLUG 环境变量可强制覆盖，
// 用于灰度测试新 slug。
func imageModelSlug(model string) string {
	if s := strings.TrimSpace(os.Getenv("CHATGPT_IMAGE_SLUG")); s != "" {
		return s
	}
	if strings.EqualFold(strings.TrimSpace(model), "gpt-image-2") {
		return "gpt-5-3"
	}
	return "auto"
}

// Download 拉取上游产物字节（files/download 返回的签名直链），走同款指纹会话。
// estuary 直链本质是 backend-api 流：必须带 Authorization，否则 403
// （image2api downloadBytes 同款）。返回内容类型为空串时由调用方按魔数嗅探。
func (p *Client) Download(ctx context.Context, credential, proxy, url string) ([]byte, string, error) {
	b, err := NewBrowserWithProxy(proxy)
	if err != nil {
		return nil, "", fmt.Errorf("download: %w", err)
	}
	defer b.Close()
	req, err := b.newReq("GET", url)
	if err != nil {
		return nil, "", err
	}
	b.fullHeaders(req, credential, "/backend-api/estuary/content", map[string]string{"accept": "*/*"})
	resp, err := req.SendWithContext(ctx)
	if err != nil {
		return nil, "", err
	}
	defer resp.Close()
	if code := resp.StatusCode(); code < 200 || code >= 300 {
		return nil, "", fmt.Errorf("download HTTP %d", code)
	}
	return resp.Body(), "", nil
}

// DownloadStream 流式拉取上游产物：返回响应体 Reader（读多少传多少，不整包进内存），
// 供执行器直通 S3 流式上传。会话随流关闭一并释放，调用方必须 Close。
// Content-Type 取响应头，空串由调用方魔数嗅探兜底。
func (p *Client) DownloadStream(ctx context.Context, credential, proxy, url string) (io.ReadCloser, string, error) {
	b, err := NewBrowserWithProxy(proxy)
	if err != nil {
		return nil, "", fmt.Errorf("download stream: %w", err)
	}
	req, err := b.newReq("GET", url)
	if err != nil {
		b.Close()
		return nil, "", err
	}
	b.fullHeaders(req, credential, "/backend-api/estuary/content", map[string]string{"accept": "*/*"})
	resp, err := req.SendStreamingWithContext(ctx)
	if err != nil {
		b.Close()
		return nil, "", err
	}
	if code := resp.StatusCode(); code < 200 || code >= 300 {
		resp.Close()
		b.Close()
		return nil, "", fmt.Errorf("download HTTP %d", code)
	}
	ct := strings.TrimSpace(resp.Header("Content-Type"))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	// 浏览器会话与响应流同生命周期：包一层合并关闭（Browser.Close 无返回值）
	return struct {
		io.Reader
		io.Closer
	}{Reader: resp, Closer: closeBoth{resp, funcCloser(b.Close)}}, ct, nil
}

type funcCloser func()

func (f funcCloser) Close() error { f(); return nil }

type closeBoth struct {
	a io.Closer
	b io.Closer
}

func (c closeBoth) Close() error {
	e1 := c.a.Close()
	e2 := c.b.Close()
	if e1 != nil {
		return e1
	}
	return e2
}

// Generate 调 ChatGPT 生成图像：返回产物签名直链（URL 型结果），不下载产物。
// retryable 标注失败是否值得换账号重试。refs 只接受已验证的裸 Base64。
func (p *Client) Generate(ctx context.Context, credential, proxy, modelCode, prompt, ratio, quality string, refs []dto.RefData) ([]dto.GeneratedResult, bool, error) {
	prompt = injectSizeHint(prompt, ratio, quality)
	// 双会话分工：bDirect 直连跑上传/配额/轮询/产物地址（账号作用域数据，
	// 不吃代理带宽）；b 走代理跑 sentinel/prepare/f.conversation 提交链
	// （令牌与 cf 校验绑该 session 出口，提交链内部不能混 IP）。
	bDirect, err0 := NewBrowserWithProxy("")
	if err0 != nil {
		return nil, false, fmt.Errorf("指纹客户端初始化失败: %w", err0)
	}
	defer bDirect.Close()
	uploadedRefs, err := bDirect.uploadReferences(ctx, credential, refs)
	if err != nil {
		return nil, true, fmt.Errorf("参考图上传失败: %w", err)
	}
	imageRefs := make([]uploadedReference, 0, len(uploadedRefs))
	for _, item := range uploadedRefs {
		if item.Kind == "image" {
			imageRefs = append(imageRefs, item)
		}
	}
	// 参考图自身也是 sediment 附件：SSE 会回显用户轮里的 sediment://<refID>，
	// 助手轮 metadata.attachments 也可能带上它。若不排除，scanForIDs/extractImageIDs
	// 会把输入原图当成产物，pollForImage 一见 sedimentID 就提前返回，最终把原图
	// 当生成结果下载回传（实测产物与参考图逐字节相同）。这里登记所有参考图 id，
	// 在收集/轮询/解析三处统一剔除。
	exclude := make(map[string]bool, len(imageRefs))
	for _, r := range imageRefs {
		if r.ID != "" {
			exclude[r.ID] = true
		}
	}
	// 0. 配额 fail-fast：额度已耗尽直接报限额，不烧整个轮询预算（额度未知则继续）
	if q, qErr := p.FetchQuota(ctx, credential, ""); qErr == nil && q != nil && q.Remaining != nil && *q.Remaining <= 0 {
		reset := "未知"
		if q.ResetAfter != nil {
			reset = q.ResetAfter.Format("2006-01-02 15:04")
		}
		return nil, false, fmt.Errorf("%w: image_gen 额度耗尽（%s 恢复）", ErrLimited, reset)
	}

	b, err1 := NewBrowserWithProxy(proxy)
	if err1 != nil {
		return nil, false, fmt.Errorf("指纹客户端初始化失败: %w", err1)
	}
	defer b.Close()

	// 1. sentinel 握手（prepare → PoW/turnstile → finalize）
	reqs, err := b.getChatRequirements(ctx, credential)
	if err != nil {
		// 可换号：arkose/CF 拦截/出口抖动都是号+出口维度的故障，换个号
		// 多半能过；内部的 ErrAuth/ErrLimited 仍由执行器 sentinel 分流。
		return nil, true, fmt.Errorf("反爬握手失败: %w", err)
	}

	// 2. f/conversation/prepare（picture_v2）→ conduit token；
	// trace id 一轮一个：prepare 与 conversation 共用（对齐抓包）。
	b.traceID = newUUID()
	conduit, err := b.prepareImageConversation(ctx, credential, reqs, prompt, modelCode, len(imageRefs) > 0)
	if err != nil {
		return nil, true, fmt.Errorf("图片会话预备失败: %w", err)
	}

	// 3. f/conversation 提交：裸连接错误（EOF/reset）重试两次再上抛（image2api 同款）
	var conversationID string
	var fileIDs, sedimentIDs []string
	for attempt := 0; ; attempt++ {
		conversationID, fileIDs, sedimentIDs, err = b.startImageGeneration(ctx, credential, prompt, reqs, conduit, modelCode, imageRefs, exclude)
		if err == nil || attempt >= submitConnectRetries || ctx.Err() != nil || !isConnResetErr(err) {
			break
		}
		time.Sleep(submitRetryBackoff)
	}
	if err != nil {
		// 一律换号重试：401/403/429/审核拒绝内部已包装成 sentinel，
		// 执行器 errors.Is 分流（判死/限额/终态）先于 retryable 生效；
		// 剩下的 4xx/网络断流多半是号态或出口抖动，换号大概率能过。
		return nil, true, fmt.Errorf("提交生成失败: %w", err)
	}

	// 4. 轮询会话取产物 id（含审核拒绝 fail-fast）。轮询只服从调用方
	// context；任务执行器传入的 10 分钟 deadline 是唯一的等待上限。
	// 轮询走直连会话：conversation 是账号作用域，不占代理带宽。
	fileIDs, sedimentIDs, err = bDirect.pollForImage(ctx, credential, conversationID, fileIDs, sedimentIDs, exclude)
	if err != nil {
		if errors.Is(err, ErrContentPolicy) || ctx.Err() != nil {
			// context deadline/cancellation 表示本次任务已经结束，不能因为
			// 轮询等待耗尽而把同一任务换到另一个账号。
			return nil, false, err
		}
		return nil, true, err
	}

	// 5. files/download 解析产物直链（多产物全部返回，执行器取第一张）——直连
	urls, err := bDirect.resolveImageURLs(ctx, credential, conversationID, fileIDs, sedimentIDs, exclude)
	if err != nil {
		return nil, true, fmt.Errorf("产物地址获取失败: %w", err)
	}
	if len(urls) == 0 {
		return nil, true, errors.New("生成结束但没有产物地址")
	}
	out := make([]dto.GeneratedResult, 0, len(urls))
	for _, u := range urls {
		out = append(out, dto.GeneratedResult{URL: u})
	}
	return out, false, nil
}

// prepareImageConversation f/conversation/prepare（图片形态：picture_v2 + 图片 slug）。
func (b *Browser) prepareImageConversation(ctx context.Context, credential string, reqs *chatRequirements, prompt, model string, hasRefs bool) (string, error) {
	path := "/backend-api/f/conversation/prepare"
	payload := map[string]any{
		"action":                 "next",
		"parent_message_id":      "client-created-root",
		"model":                  imageModelSlug(model),
		"timezone_offset_min":    -480,
		"timezone":               "Asia/Shanghai",
		"conversation_mode":      map[string]any{"kind": "primary_assistant"},
		"system_hints":           []string{"picture_v2"},
		"supports_buffering":     true,
		"supported_encodings":    []string{"v1"},
		"client_contextual_info": map[string]any{"app_name": "chatgpt.com"},
	}
	if hasRefs {
		payload["client_prepare_state"] = "none"
	} else {
		payload["client_prepare_state"] = "success"
		payload["partial_query"] = map[string]any{
			"id":      newUUID(),
			"author":  map[string]any{"role": "user"},
			"content": map[string]any{"content_type": "text", "parts": []string{prompt}},
		}
	}
	body, _ := json.Marshal(payload)
	req, err := b.newReq("POST", apiURL(path))
	if err != nil {
		return "", err
	}
	b.imageHeaders(req, credential, path, reqs, "no-token", "application/json")
	req.SetBodyBytes(body)
	resp, err := req.SendWithContext(ctx)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrTemporaryUpstream, err)
	}
	defer resp.Close()
	if err := ensureOK(resp.StatusCode(), resp.Body(), "image_prepare"); err != nil {
		return "", err
	}
	var data map[string]any
	if err := json.Unmarshal(resp.Body(), &data); err != nil {
		return "", err
	}
	conduit := strings.TrimSpace(stringValue(data["conduit_token"]))
	if conduit == "" {
		return "", errors.New("image_prepare 未返回 conduit_token")
	}
	return conduit, nil
}

// imageHeaders 生成链路请求头（image2api imageHeaders 同款）。
func (b *Browser) imageHeaders(req *browser.Request, credential, path string, reqs *chatRequirements, conduitToken, accept string) {
	extra := map[string]string{
		"content-type": "application/json",
		"accept":       accept,
		"openai-sentinel-chat-requirements-token": reqs.Token,
	}
	if reqs.ProofToken != "" {
		extra["openai-sentinel-proof-token"] = reqs.ProofToken
	}
	if reqs.TurnstileToken != "" {
		extra["openai-sentinel-turnstile-token"] = reqs.TurnstileToken
	}
	if conduitToken != "" {
		extra["x-conduit-token"] = conduitToken
	}
	if b.traceID != "" {
		extra["x-oai-turn-trace-id"] = b.traceID
	}
	b.fullHeaders(req, credential, path, extra)
}

// startImageGeneration f/conversation 提交（SSE）：收集 conversation_id 与内联产物 id，
// 空闲看门狗防 SSE 静默挂死（image2api 同款）。
func (b *Browser) startImageGeneration(ctx context.Context, credential, prompt string, reqs *chatRequirements, conduitToken, model string, refs []uploadedReference, exclude map[string]bool) (string, []string, []string, error) {
	path := "/backend-api/f/conversation"
	// 对齐网页端：picture_v2 提示词以 "@创建图片" 生态提及打头，custom_symbol_offset
	// 标记该提及，服务端据此把这一轮路由到图片生成。
	content := map[string]any{"content_type": "text", "parts": []string{pictureV2Command + " " + prompt}}
	metadata := map[string]any{
		"system_hints": []string{"picture_v2"},
		"serialization_metadata": map[string]any{
			"custom_symbol_offsets": []any{
				map[string]any{
					"id":         "picture_v2",
					"symbol":     "ecosystemMention",
					"startIndex": 0,
					"endIndex":   pictureV2MentionEnd,
				},
			},
		},
	}
	if len(refs) > 0 {
		// 参考图轮次对齐网页端（2026-08-28 抓包）：image_asset_pointer(sediment://) parts
		// + metadata.attachments，无前导提及、custom_symbol_offsets 置空。
		parts := []any{}
		attachments := make([]map[string]any, 0, len(refs))
		for _, r := range refs {
			parts = append(parts, map[string]any{
				"content_type":  "image_asset_pointer",
				"asset_pointer": "sediment://" + r.ID,
				"size_bytes":    r.Size,
				"width":         r.Width,
				"height":        r.Height,
			})
			attachments = append(attachments, map[string]any{
				"id": r.ID, "size": r.Size, "name": r.Name, "mime_type": r.MIME,
				"width": r.Width, "height": r.Height, "source": "local",
			})
		}
		parts = append(parts, prompt)
		content = map[string]any{"content_type": "multimodal_text", "parts": parts}
		metadata["attachments"] = attachments
		metadata["serialization_metadata"] = map[string]any{"custom_symbol_offsets": []any{}}
	}
	payload := map[string]any{
		"action": "next",
		"messages": []map[string]any{{
			"id":          newUUID(),
			"author":      map[string]any{"role": "user"},
			"create_time": float64(timeMillis()) / 1000.0,
			"content":     content,
			"metadata":    metadata,
		}},
		"parent_message_id":                    "client-created-root",
		"model":                                imageModelSlug(model),
		"client_prepare_state":                 "success",
		"timezone_offset_min":                  -480,
		"timezone":                             "Asia/Shanghai",
		"conversation_mode":                    map[string]any{"kind": "primary_assistant"},
		"enable_message_followups":             true,
		"system_hints":                         []string{"picture_v2"},
		"supports_buffering":                   true,
		"supported_encodings":                  []string{"v1"},
		"client_contextual_info":               map[string]any{"is_dark_mode": false, "time_since_loaded": 1200, "page_height": 1072, "page_width": 1724, "pixel_ratio": 1.2, "screen_height": 1440, "screen_width": 2560, "app_name": "chatgpt.com", "has_web_push_capabilities": true, "web_push_notification_permission": "default"},
		"paragen_cot_summary_display_override": "allow",
		"force_parallel_switch":                "auto",
		"local_function_names":                 []string{"local.continue_in_work"},
	}
	body, _ := json.Marshal(payload)
	req, err := b.newReq("POST", apiURL(path))
	if err != nil {
		return "", nil, nil, err
	}
	b.imageHeaders(req, credential, path, reqs, conduitToken, "text/event-stream")
	req.SetBodyBytes(body)
	resp, err := req.SendStreamingWithContext(ctx)
	if err != nil {
		return "", nil, nil, fmt.Errorf("%w: %v", ErrTemporaryUpstream, err)
	}
	defer resp.Close()
	if code := resp.StatusCode(); code < 200 || code >= 300 {
		buf := make([]byte, 4096)
		n, _ := resp.Read(buf)
		return "", nil, nil, ensureOK(code, buf[:n], "image_start")
	}

	conversationID := ""
	asyncStarted := false
	var fileIDs, sedimentIDs []string
	var trail []string // 上游原始事件留档：no-async-marker 时输出，供定位真实原因
	scanner := bufio.NewScanner(resp)
	scanner.Buffer(make([]byte, 0, 1024*1024), 8*1024*1024)
	// 空闲看门狗：SSE 渲染期间靠 ~15s 一次的 ": ping" 保活；只在真正静默超过
	// sseIdleGrace 时关流（每次收到行即重置），避免渲染中途被误杀。
	activity := make(chan struct{}, 1)
	watchdogDone := make(chan struct{})
	defer close(watchdogDone)
	go func() {
		timer := time.NewTimer(sseIdleGrace)
		defer timer.Stop()
		for {
			select {
			case <-activity:
				if !timer.Stop() {
					<-timer.C
				}
				timer.Reset(sseIdleGrace)
			case <-timer.C:
				resp.Close()
				return
			case <-watchdogDone:
				return
			}
		}
	}()
	// markerStart：会话建立时刻。超时检查必须放在 ID 解析之后——图片工具响应
	// 常在 15s+ 才到达，提前检查会把成功产物当失败丢弃。
	markerStart := time.Time{}
	for scanner.Scan() {
		select {
		case activity <- struct{}{}:
		default:
		}
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "" {
			continue
		}
		if data != "[DONE]" && len(trail) < 20 && !strings.Contains(data, "resume_conversation_token") {
			clipped := data
			if len(clipped) > 300 {
				clipped = clipped[:300]
			}
			trail = append(trail, clipped)
		}
		if data == "[DONE]" {
			break
		}
		if sseContentPolicyRejection(data) {
			return "", nil, nil, fmt.Errorf("%w: upstream content policy rejection", ErrContentPolicy)
		}
		if conversationID == "" {
			if match := conversationIDRE.FindStringSubmatch(data); len(match) >= 2 {
				conversationID = match[1]
				markerStart = time.Now()
			}
		}
		newFiles, newSeds := scanForIDs(data)
		// 剔除参考图 id：SSE 回显的用户轮含 sediment://<refID>，不能当产物，
		// 否则下面 len(sedimentIDs)>0 会误判“已出图”提前关流。
		newFiles = dropIDs(newFiles, exclude)
		newSeds = dropIDs(newSeds, exclude)
		fileIDs = mergeStrings(fileIDs, newFiles)
		sedimentIDs = mergeStrings(sedimentIDs, newSeds)
		if !asyncStarted && containsAsyncMarker(data) {
			asyncStarted = true
		}
		if conversationID != "" && (asyncStarted || len(fileIDs) > 0 || len(sedimentIDs) > 0) {
			break
		}
		// 60s 无任何启动迹象才放弃（ID 解析已先行，不会误杀已到达的产物）。
		if !markerStart.IsZero() && time.Since(markerStart) > markerDeadline && !asyncStarted && len(fileIDs) == 0 && len(sedimentIDs) == 0 {
			break
		}
	}
	if conversationID == "" {
		return "", nil, nil, errors.New("chatgpt SSE closed without conversation_id")
	}
	// 有会话 id 但 SSE 内没解析到启动迹象：不再当硬错误。实测（2026-08-30）
	// 上游图片工具响应 15-40s 到达，且大 JSON 会被 SSE 分片，逐行匹配可能漏掉
	// asset_pointer。只要会话建立，交给 pollForImage 拉完整会话 JSON 验证——
	// extractImageIDs 递归解析完整结构，不受分片影响；轮询超时才真正报错。
	if !asyncStarted && len(fileIDs) == 0 && len(sedimentIDs) == 0 {
		log.Printf("chatgpt: no marker in stream, deferring to poll conv=%s events: %s", conversationID, strings.Join(trail, " | "))
	}
	return conversationID, fileIDs, sedimentIDs, nil
}

// getConversation 拉会话全量 JSON。
func (b *Browser) getConversation(ctx context.Context, credential, conversationID string) (map[string]any, error) {
	path := "/backend-api/conversation/" + conversationID
	req, err := b.newReq("GET", apiURL(path))
	if err != nil {
		return nil, err
	}
	b.fullHeaders(req, credential, path, map[string]string{"accept": "application/json"})
	resp, err := req.SendWithContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTemporaryUpstream, err)
	}
	defer resp.Close()
	if err := ensureOK(resp.StatusCode(), resp.Body(), "get_conversation"); err != nil {
		return nil, err
	}
	var conv map[string]any
	if err := json.Unmarshal(resp.Body(), &conv); err != nil {
		return nil, err
	}
	return conv, nil
}

// pollForImage 轮询会话取产物 id；审核拒绝/纯文本闭环 fail-fast（image2api 同款）。
//
// 轮询没有 provider 自己的固定超时：任务层传入的 context deadline 是唯一
// 的等待上限。这样图片生成处于 pending 时可以持续等待，而不会在约 110 秒
// 后被误判为临时失败并换号。所有等待都可被 context 取消。
func (b *Browser) pollForImage(ctx context.Context, credential, conversationID string, initialFileIDs, initialSedimentIDs []string, exclude map[string]bool) ([]string, []string, error) {
	return pollForImageWith(ctx, initialFileIDs, initialSedimentIDs, exclude,
		func(fetchCtx context.Context) (map[string]any, error) {
			return b.getConversation(fetchCtx, credential, conversationID)
		}, waitForContext)
}

type conversationFetcher func(context.Context) (map[string]any, error)
type pollWaiter func(context.Context, time.Duration) error

// pollForImageWith contains the state machine separately from the HTTP client so
// polling behavior can be tested without a live ChatGPT session.
func pollForImageWith(ctx context.Context, initialFileIDs, initialSedimentIDs []string, exclude map[string]bool, fetch conversationFetcher, wait pollWaiter) ([]string, []string, error) {
	fileIDs := dropIDs(append([]string{}, initialFileIDs...), exclude)
	sedimentIDs := dropIDs(append([]string{}, initialSedimentIDs...), exclude)
	initialWait := 2 * time.Second
	if len(fileIDs) == 0 {
		initialWait = 8 * time.Second
	}
	if err := wait(ctx, initialWait); err != nil {
		return nil, nil, err
	}

	attempt := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		attempt++
		conv, err := fetch(ctx)
		if err != nil {
			// A request can report a wrapped temporary error at the same time
			// that its context expires. Preserve the context result so the
			// executor does not treat task expiry as an account error.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, nil, ctxErr
			}
			if errors.Is(err, ErrTemporaryUpstream) {
				backoff := time.Duration(minInt(1<<minInt(attempt, 4), 8)) * time.Second
				if waitErr := wait(ctx, backoff); waitErr != nil {
					return nil, nil, waitErr
				}
				continue
			}
			// Explicit authentication/rate-limit responses and other terminal
			// upstream classifications are returned unchanged.
			return nil, nil, err
		}
		newFiles, newSeds := extractImageIDs(conv)
		fileIDs = mergeStrings(fileIDs, dropIDs(newFiles, exclude))
		sedimentIDs = mergeStrings(sedimentIDs, dropIDs(newSeds, exclude))
		// 审核拒绝 fail-fast：助手轮携带拒绝话术且无任何产物，轮询到超时纯属浪费。
		if len(fileIDs) == 0 && len(sedimentIDs) == 0 &&
			(conversationRejected(conv) || conversationEndedWithoutImage(conv)) {
			return nil, nil, ErrContentPolicy
		}
		if len(fileIDs) > 0 || len(sedimentIDs) > 0 {
			if err := wait(ctx, 2*time.Second); err != nil {
				return nil, nil, err
			}
			conv, err = fetch(ctx)
			if err == nil {
				finalFiles, finalSeds := extractImageIDs(conv)
				fileIDs = mergeStrings(fileIDs, dropIDs(finalFiles, exclude))
				sedimentIDs = mergeStrings(sedimentIDs, dropIDs(finalSeds, exclude))
			}
			return fileIDs, sedimentIDs, nil
		}
		if err := wait(ctx, 5*time.Second); err != nil {
			return nil, nil, err
		}
	}
}

// waitForContext replaces uninterruptible sleeps in the image polling path.
func waitForContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// getFileDownloadURL 产物直链：新式 files/download 带会话参数，老式兜底。
func (b *Browser) getFileDownloadURL(ctx context.Context, credential, conversationID, fileID string, inline bool) (string, error) {
	paths := []string{
		"/backend-api/files/download/" + fileID + "?conversation_id=" + conversationID + "&inline=" + strconv.FormatBool(inline),
		"/backend-api/files/" + fileID + "/download",
	}
	var lastErr error
	for _, path := range paths {
		rawURL, err := b.fetchDownloadURL(ctx, credential, path)
		if err == nil && rawURL != "" {
			return rawURL, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	return "", lastErr
}

func (b *Browser) fetchDownloadURL(ctx context.Context, credential, path string) (string, error) {
	req, err := b.newReq("GET", apiURL(path))
	if err != nil {
		return "", err
	}
	b.fullHeaders(req, credential, path, map[string]string{"accept": "application/json"})
	resp, err := req.SendWithContext(ctx)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrTemporaryUpstream, err)
	}
	defer resp.Close()
	if err := ensureOK(resp.StatusCode(), resp.Body(), "file_download_url"); err != nil {
		return "", err
	}
	var payload map[string]any
	if err := json.Unmarshal(resp.Body(), &payload); err != nil {
		return "", err
	}
	rawURL := strings.TrimSpace(stringValue(payload["download_url"]))
	if rawURL == "" {
		rawURL = strings.TrimSpace(stringValue(payload["url"]))
	}
	return rawURL, nil
}

// resolveImageURLs file id → 签名直链（sediment 走会话附件下载路径）。
func (b *Browser) resolveImageURLs(ctx context.Context, credential, conversationID string, fileIDs, sedimentIDs []string, exclude map[string]bool) ([]string, error) {
	// 兜底再剔一次参考图 id：即便上游把原图挂在产物位，也不下载回传。
	fileIDs = dropIDs(fileIDs, exclude)
	sedimentIDs = dropIDs(sedimentIDs, exclude)
	var urls []string
	for _, fileID := range fileIDs {
		if fileID == "file_upload" {
			continue
		}
		rawURL, err := b.getFileDownloadURL(ctx, credential, conversationID, fileID, false)
		if err != nil {
			continue
		}
		if rawURL != "" && !containsString(urls, rawURL) {
			urls = append(urls, rawURL)
		}
	}
	for _, sedimentID := range sedimentIDs {
		path := "/backend-api/conversation/" + conversationID + "/attachment/" + sedimentID + "/download"
		req, err := b.newReq("GET", apiURL(path))
		if err != nil {
			continue
		}
		b.fullHeaders(req, credential, path, map[string]string{"accept": "application/json"})
		resp, err := req.SendWithContext(ctx)
		if err != nil {
			continue
		}
		body := resp.Body()
		code := resp.StatusCode()
		resp.Close()
		if code < 200 || code >= 300 {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(body, &payload) != nil {
			continue
		}
		rawURL := strings.TrimSpace(stringValue(payload["download_url"]))
		if rawURL == "" {
			rawURL = strings.TrimSpace(stringValue(payload["url"]))
		}
		if rawURL != "" && !containsString(urls, rawURL) {
			urls = append(urls, rawURL)
		}
	}
	return urls, nil
}

func short(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
