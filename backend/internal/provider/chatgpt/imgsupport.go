package chatgpt

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/cyi-cc/proxy2api/backend/internal/util"
)

// image2api 同源常量：SSE 空闲看门狗、picture_v2 生态指令、提交重试。
const (
	sseIdleGrace = 45 * time.Second
	// markerDeadline：会话建立后图片管线仍未出现任何启动标记的放弃时限。
	// 上游随机不启动时靠它提前关流换号，不等 45s 空闲看门狗或上游关流。
	markerDeadline = 60 * time.Second

	// pictureV2Command 网页端 picture_v2 提示词前缀的 "@创建图片" 生态提及；
	// 服务端靠提及 + custom_symbol_offset 识别图片指令，必须原样带上。
	pictureV2Command = "@创建图片"
	// pictureV2MentionEnd pictureV2Command 的 UTF-16 长度（ecosystemMention 的 endIndex）。
	pictureV2MentionEnd = 5

	submitConnectRetries = 2
	submitRetryBackoff   = 500 * time.Millisecond
)

var (
	fileServiceIDPattern = regexp.MustCompile(`file-service://([A-Za-z0-9_-]+)`)
	sedimentIDPattern    = regexp.MustCompile(`sediment://([A-Za-z0-9_-]+)`)
	realImageIDPattern   = regexp.MustCompile(`\bfile_00000000[a-f0-9]{24}\b`)
	conversationIDRE     = regexp.MustCompile(`"conversation_id"\s*:\s*"([^"]+)"`)

	// asyncMarkers 表示 ChatGPT 已接受提示词并进入异步图片管线（图后续经会话
	// 轮询送达而非 SSE 内联）。出现 = 正在生成，继续轮询，不是失败。
	asyncMarkers = []string{"image_gen_async", "image_gen_task_id", "trigger_async_ux", "ImageGenToolTemporal", "image_gen_title"}
)

func containsAsyncMarker(text string) bool {
	for _, m := range asyncMarkers {
		if strings.Contains(text, m) {
			return true
		}
	}
	return false
}

// ensureOK 非 2xx 按语义分类（对齐 image2api；429 归入 vividai 的 ErrLimited 语义）。
func ensureOK(statusCode int, body []byte, context string) error {
	if statusCode >= 200 && statusCode < 300 {
		return nil
	}
	switch statusCode {
	case 401:
		return fmt.Errorf("%w: %s %d %s", ErrAuth, context, statusCode, short(string(body), 400))
	case 403:
		// Cloudflare 拦截页 = 出口被风控，换出口即可；账号本身没死。
		if looksLikeCloudflareBlock(string(body)) {
			return fmt.Errorf("%w: %s 出口被 Cloudflare 拦截 %d %s", ErrTemporaryUpstream, context, statusCode, short(string(body), 200))
		}
		return fmt.Errorf("%w: %s %d %s", ErrAuth, context, statusCode, short(string(body), 400))
	case 429:
		return fmt.Errorf("%w: %s 429 %s", ErrLimited, context, short(string(body), 400))
	case 400:
		// 上游安全系统拒绝：换账号无意义（同一图/词在任何号都被拒），
		// 必须终态失败并给出可读原因，不能当可重试错误烧账号。
		lower := strings.ToLower(string(body))
		if strings.Contains(lower, "safety") || strings.Contains(lower, "not allowed") {
			// 只做内部标记：用户可见文案由 service 层按错误类型统一生成，
			// 上游细节不外露（也避免同一错误在不同渠道文案不一致）。
			return fmt.Errorf("%w: upstream safety rejection", ErrContentPolicy)
		}
		return fmt.Errorf("%s: %d %s", context, statusCode, short(string(body), 400))
	case 500, 502, 503, 504:
		return fmt.Errorf("%w: %s %d %s", ErrTemporaryUpstream, context, statusCode, short(string(body), 400))
	default:
		return fmt.Errorf("%s: %d %s", context, statusCode, short(string(body), 400))
	}
}

func injectSizeHint(prompt, aspectRatio, resolution string) string {
	base := strings.TrimSpace(prompt)
	ratio := strings.TrimSpace(aspectRatio)
	quality := strings.TrimSpace(resolution)
	if ratio == "" || strings.EqualFold(ratio, "auto") {
		return base
	}
	if size, err := util.ResolutionFor(quality, ratio); err == nil {
		return fmt.Sprintf("%s\n\n图像参数：size=%dx%d，宽高比=%s，分辨率档位=%s。", base, size.Width, size.Height, ratio, quality)
	}
	return base + "\n\n将宽高比设为 " + ratio
}

func scanForIDs(text string) ([]string, []string) {
	var fileIDs []string
	for _, id := range fileServiceIDPattern.FindAllStringSubmatch(text, -1) {
		if len(id) >= 2 && id[1] != "file_upload" && !containsString(fileIDs, id[1]) {
			fileIDs = append(fileIDs, id[1])
		}
	}
	for _, id := range realImageIDPattern.FindAllString(text, -1) {
		if !containsString(fileIDs, id) {
			fileIDs = append(fileIDs, id)
		}
	}
	var sedimentIDs []string
	for _, id := range sedimentIDPattern.FindAllStringSubmatch(text, -1) {
		if len(id) >= 2 && !containsString(sedimentIDs, id[1]) {
			sedimentIDs = append(sedimentIDs, id[1])
		}
	}
	return fileIDs, sedimentIDs
}

func extractImageIDs(conversation map[string]any) ([]string, []string) {
	var fileIDs, sedimentIDs []string
	mapping, _ := conversation["mapping"].(map[string]any)
	for _, rawNode := range mapping {
		node, _ := rawNode.(map[string]any)
		message, _ := node["message"].(map[string]any)
		author, _ := message["author"].(map[string]any)
		role := strings.ToLower(strings.TrimSpace(stringValue(author["role"])))
		if role != "tool" && role != "assistant" {
			continue
		}
		walkForIDs(message["content"], &fileIDs, &sedimentIDs)
		walkForIDs(message["metadata"], &fileIDs, &sedimentIDs)
	}
	return fileIDs, sedimentIDs
}

func walkForIDs(value any, fileIDs, sedimentIDs *[]string) {
	switch x := value.(type) {
	case string:
		newFiles, newSeds := scanForIDs(x)
		*fileIDs = mergeStrings(*fileIDs, newFiles)
		*sedimentIDs = mergeStrings(*sedimentIDs, newSeds)
	case map[string]any:
		for _, item := range x {
			walkForIDs(item, fileIDs, sedimentIDs)
		}
	case []any:
		for _, item := range x {
			walkForIDs(item, fileIDs, sedimentIDs)
		}
	}
}

func mergeStrings(dst, src []string) []string {
	for _, item := range src {
		if !containsString(dst, item) {
			dst = append(dst, item)
		}
	}
	return dst
}

func containsString(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func dropIDs(ids []string, exclude map[string]bool) []string {
	if len(exclude) == 0 || len(ids) == 0 {
		return ids
	}
	out := ids[:0]
	for _, id := range ids {
		if !exclude[id] {
			out = append(out, id)
		}
	}
	return out
}

// collectText 递归拼接 value 下所有字符串。
func collectText(value any, sb *strings.Builder) {
	switch x := value.(type) {
	case string:
		sb.WriteString(x)
		sb.WriteByte('\n')
	case map[string]any:
		for _, item := range x {
			collectText(item, sb)
		}
	case []any:
		for _, item := range x {
			collectText(item, sb)
		}
	}
}

// sseContentPolicyRejection 解析 SSE JSON 内嵌文本，捕捉上游明确的审核回复。
// 仅有 skipped_mainline 不在这里判定，避免把容量卸载误报成审核。
func sseContentPolicyRejection(data string) bool {
	if detectContentPolicyRejection(data) {
		return true
	}
	var value any
	if json.Unmarshal([]byte(data), &value) != nil {
		return false
	}
	var text strings.Builder
	collectText(value, &text)
	return detectContentPolicyRejection(text.String())
}

// conversationRejected 会话任一助手轮命中审核拒绝话术。
func conversationRejected(conversation map[string]any) bool {
	mapping, _ := conversation["mapping"].(map[string]any)
	for _, rawNode := range mapping {
		node, _ := rawNode.(map[string]any)
		message, _ := node["message"].(map[string]any)
		if message == nil {
			continue
		}
		author, _ := message["author"].(map[string]any)
		role := strings.ToLower(strings.TrimSpace(stringValue(author["role"])))
		if role != "assistant" {
			continue
		}
		var sb strings.Builder
		collectText(message["content"], &sb)
		if detectContentPolicyRejection(sb.String()) {
			return true
		}
	}
	return false
}

// conversationEndedWithoutImage 模型以纯文本收尾且从未进入图片管线（无 tool 轮、
// 无 image_gen 任务）。审核拒绝会本地化，这里按结构捕捉任意语言的拒绝：
// 纯文本闭环不可能再出图，继续轮询只是烧预算。
func conversationEndedWithoutImage(conversation map[string]any) bool {
	mapping, _ := conversation["mapping"].(map[string]any)
	if len(mapping) == 0 {
		return false
	}
	for _, rawNode := range mapping {
		node, _ := rawNode.(map[string]any)
		message, _ := node["message"].(map[string]any)
		if message == nil {
			continue
		}
		if metadata, _ := message["metadata"].(map[string]any); metadata != nil {
			if stringValue(metadata["image_gen_task_id"]) != "" || metadata["image_gen_async"] == true {
				return false
			}
		}
		author, _ := message["author"].(map[string]any)
		role := strings.ToLower(strings.TrimSpace(stringValue(author["role"])))
		if role == "tool" {
			return false
		}
		if role == "assistant" {
			if content, _ := message["content"].(map[string]any); content != nil {
				// 只有 tool 调用类内容才算生成进行中；model_editable_context /
				// thoughts 等上下文节点在拒绝轮上也会出现，不能抑制检测。
				// 例外：code 里只有 {"skipped_mainline":true} 是容量卸载占位
				// （上游把图片请求跳过后的壳），后面跟着的往往就是拒答文本，
				// 不能当成生成进行中。
				var sb strings.Builder
				collectText(content, &sb)
				if strings.Contains(sb.String(), "skipped_mainline") {
					continue
				}
				switch stringValue(content["content_type"]) {
				case "code", "multimodal_text":
					return false
				}
			}
		}
	}
	for _, rawNode := range mapping {
		node, _ := rawNode.(map[string]any)
		message, _ := node["message"].(map[string]any)
		if message == nil {
			continue
		}
		author, _ := message["author"].(map[string]any)
		if strings.ToLower(strings.TrimSpace(stringValue(author["role"]))) != "assistant" {
			continue
		}
		if message["end_turn"] != true || stringValue(message["status"]) != "finished_successfully" {
			continue
		}
		var sb strings.Builder
		collectText(message["content"], &sb)
		if strings.TrimSpace(sb.String()) != "" {
			return true
		}
	}
	return false
}

// isConnResetErr 裸连接层失败（对端在响应前断开）：未收到响应即未建会话，可安全重试。
func isConnResetErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, m := range []string{"eof", "connection reset", "reset by peer", "broken pipe", "connection refused"} {
		if strings.Contains(msg, m) {
			return true
		}
	}
	return false
}
