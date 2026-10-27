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
	reVideoURL  = regexp.MustCompile(`https://[^"\\\s]+(?:\.mp4|\.webm|/video/[^\s"\\]+)[^"\\\s]*`)
)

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
		if url := reVideoURL.FindString(resp); url != "" {
			return strings.ReplaceAll(url, `\/`, `/`), nil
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
