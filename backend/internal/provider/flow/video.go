package flow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// 直连出片：YhhmEf 提交 → jwpduf 轮询 → 从响应里提取视频直链。
// 参数结构照 flow2api 抓包：
//
//	提交 YhhmEf  : [ [[request]], projectContext, [uuid,2] ]
//	轮询 jwpduf  : [ null, null, [[operationId], ...] ]
var (
	reMediaUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// extractFlowVideoURL 在 batchexecute 文本里取完整的签名直链。
// 不能只用正则截断：URL 里的 = & 被写成 \u003d \u0026，必须在引号边界处停下再反转义。
func extractFlowVideoURL(resp string) string {
	for _, marker := range []string{
		"https://flow-content.google/video/",
		"https://flow-content.google/image/",
	} {
		idx := strings.Index(resp, marker)
		if idx < 0 {
			continue
		}
		rest := resp[idx:]
		end := len(rest)
		for i := 0; i < len(rest); i++ {
			if rest[i] == '\\' {
				// \" 是 JSON 里的引号（URL 结束），其它转义跳过
				if i+1 < len(rest) && rest[i+1] == '"' {
					end = i
					break
				}
				i++
				continue
			}
			if rest[i] == '"' {
				end = i
				break
			}
		}
		return unescapeFlowURL(rest[:end])
	}
	return ""
}

// SubmitVideo 提交一次文生/参考图视频，返回 operation id 列表。
func (c *ProtoClient) SubmitVideo(ctx context.Context, projectID, prompt, modelKey, aspect, recaptcha, sessionID string) ([]string, error) {
	info, err := c.Bootstrap(ctx, projectID)
	if err != nil {
		return nil, err
	}
	arg := BuildVideoTextArgument(projectID, prompt, modelKey, aspect, recaptcha, sessionID)
	resp, err := c.CallRPC(ctx, info, "/project/"+projectID, "YhhmEf", arg)
	if err != nil {
		return nil, err
	}
	frames, perr := ParseBatchResponse(resp)
	if perr != nil {
		// 返回体不是 JSON 时，至少把原文带出去方便排查
		return nil, fmt.Errorf("flow: 提交响应无法解析: %s", truncateFlow(resp, 400))
	}
	payload, perr := BatchPayload(frames, "YhhmEf")
	if perr != nil {
		return nil, perr
	}
	ids := collectOperationIDs(payload, projectID)
	if len(ids) == 0 {
		return nil, fmt.Errorf("flow: 提交未返回 operation id: %s", truncateFlow(fmt.Sprint(payload), 400))
	}
	if os.Getenv("FLOW_POLL_DEBUG") == "1" {
		dir := os.Getenv("FLOW_POLL_DEBUG_DIR")
		if dir == "" {
			dir = os.TempDir()
		}
		_ = os.WriteFile(filepath.Join(dir, "_submit.txt"), []byte(fmt.Sprintf("%v\n\n%s", ids, truncateFlow(fmt.Sprint(payload), 4000))), 0o644)
	}
	return ids, nil
}

// PollVideo 轮询直到出现可下载的视频地址（或超时）。
func (c *ProtoClient) PollVideo(ctx context.Context, projectID string, operationIDs []string) (string, error) {
	if len(operationIDs) == 0 {
		return "", errors.New("flow: 没有 operation id")
	}
	info, err := c.Bootstrap(ctx, projectID)
	if err != nil {
		return "", err
	}
	// 引擎的轮询参数是“每个 operation id 各自包一层”：[[id1],[id2]]，
	// 扁平数组会被服务端判 [3]。
	ready := make([]string, 0, len(operationIDs))
	for _, id := range operationIDs {
		ready = append(ready, id)
	}
	buildArg := func(ids []string) []any {
		lists := make([][]string, 0, len(ids))
		for _, id := range ids {
			lists = append(lists, []string{id})
		}
		return []any{nil, nil, lists}
	}
	arg := buildArg(ready)
	deadline := time.Now().Add(20 * time.Minute)
	for i := 0; time.Now().Before(deadline); i++ {
		resp, err := c.CallRPC(ctx, info, "/project/"+projectID, "jwpduf", arg)
		if err != nil {
			return "", err
		}
		// 调试：把前几次轮询响应落盘，便于对齐结构（FLOW_POLL_DEBUG=1）
		if os.Getenv("FLOW_POLL_DEBUG") == "1" && i < 3 {
			dir := os.Getenv("FLOW_POLL_DEBUG_DIR")
			if dir == "" {
				dir = os.TempDir()
			}
			_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("_poll%d.txt", i+1)), []byte(resp), 0o644)
		}
		if url := extractFlowVideoURL(resp); url != "" {
			return url, nil
		}
		// jwpduf 只给状态；真正的直链在 as29s（参数是媒体 id）。
		// HAR 抓包确认：as29s 返回的记录里带 https://flow-content.google/video/...
		for _, id := range ready {
			if !reMediaUUID.MatchString(id) {
				continue
			}
			detail, derr := c.CallRPC(ctx, info, "/project/"+projectID, "as29s", []any{id})
			if derr != nil {
				continue
			}
			if u := extractFlowVideoURL(detail); u != "" {
				return u, nil
			}
		}
		// 提交响应里会有多个 UUID，其中只有 media id 有效；把返回
		// “Media not found” 的 id 剔除，后面只轮询真正存在的那些。
		if strings.Contains(resp, "Media not found") && len(ready) > 1 {
			kept := make([]string, 0, len(ready))
			for _, id := range ready {
				marker := fmt.Sprintf("\"%s\"", id)
				idx := strings.Index(resp, marker)
				if idx < 0 {
					kept = append(kept, id)
					continue
				}
				tail := resp[idx:]
				if cut := strings.Index(tail, "\"generic\""); cut > 0 {
					tail = tail[:cut]
				}
				if strings.Contains(tail, "Media not found") {
					continue
				}
				kept = append(kept, id)
			}
			if len(kept) > 0 && len(kept) < len(ready) {
				ready = kept
				arg = buildArg(ready)
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(6 * time.Second):
		}
	}
	return "", errors.New("flow: 轮询超时，未拿到视频地址")
}

// collectOperationIDs 在提交响应里找出 UUID 形态的 operation id（排除 projectID）。
func collectOperationIDs(v any, projectID string) []string {
	seen := map[string]bool{}
	var out []string
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case string:
			if reMediaUUID.MatchString(t) && t != projectID && !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		case []any:
			for _, i := range t {
				walk(i)
			}
		case map[string]any:
			for _, i := range t {
				walk(i)
			}
		}
	}
	walk(v)
	return out
}

func truncateFlow(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// unescapeFlowURL 还原 batchexecute 文本里的 JSON 转义（\u003d -> = 等）。
// 不还原的话签名 URL 会带转义字符去请求，CDN 直接返回 403。
func unescapeFlowURL(u string) string {
	r := strings.NewReplacer(
		`\/`, `/`,
		`\u003d`, `=`, `\u003D`, `=`,
		`\u0026`, `&`,
		`\u003f`, `?`, `\u003F`, `?`,
		`\u003c`, `<`, `\u003e`, `>`,
		`\=`, `=`, `\&`, `&`, `\?`, `?`,
	)
	return r.Replace(u)
}
