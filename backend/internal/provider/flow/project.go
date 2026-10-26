package flow

import (
	"context"
	"fmt"
)

// CreateProject 用前端 RPC 建一个 Flow 项目，返回 projectId。
// rpc=jHPbke，参数（抓自 flow2api）：["projects/*", [null,[标题]], [null,22]]
// 纯直连：不经过任何本地/住宅代理。
func (c *ProtoClient) CreateProject(ctx context.Context, title string) (string, error) {
	if title == "" {
		title = "flow2api"
	}
	info, err := c.Bootstrap(ctx, "")
	if err != nil {
		return "", err
	}
	arg := []any{
		"projects/*",
		[]any{nil, []any{title}},
		[]any{nil, 22},
	}
	resp, err := c.CallRPC(ctx, info, "/projects", "jHPbke", arg)
	if err != nil {
		return "", err
	}
	frames, err := ParseBatchResponse(resp)
	if err != nil {
		return "", err
	}
	payload, err := BatchPayload(frames, "jHPbke")
	if err != nil {
		return "", err
	}
	id := extractProjectID(payload)
	if id == "" {
		return "", fmt.Errorf("flow: createProject 响应里没有 projectId")
	}
	return id, nil
}

// extractProjectID 在 RPC 响应里找形如 UUID 的项目 id。
func extractProjectID(v any) string {
	switch t := v.(type) {
	case string:
		if isUUID(t) {
			return t
		}
	case []any:
		for _, item := range t {
			if id := extractProjectID(item); id != "" {
				return id
			}
		}
	case map[string]any:
		for _, item := range t {
			if id := extractProjectID(item); id != "" {
				return id
			}
		}
	}
	return ""
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
				return false
			}
		}
	}
	return true
}
