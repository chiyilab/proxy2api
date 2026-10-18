package chatgpt

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Quota 上游配额探测结果（对齐 image2api FetchImageQuota 的语义）
type Quota struct {
	Remaining  *int       // nil = 上游没给（未知）；0 不该出现（导入探测已拦）
	ResetAfter *time.Time // 上游恢复时间；nil = 未知（默认次日同时刻）
	AuthFailed bool       // 401：凭据失效，号死
}

// FetchQuota 调 conversation/init 读图像配额。
// 网络错误返回 err（调用方下轮再试）；401 → AuthFailed=true；解析成功返回配额。
func (p *Client) FetchQuota(ctx context.Context, credential, proxy string) (*Quota, error) {
	b, err := NewBrowserWithProxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("quota probe: %w", err)
	}
	defer b.Close()
	var payload struct {
		LimitsProgress []struct {
			FeatureName string `json:"feature_name"`
			Remaining   any    `json:"remaining"`
			ResetAfter  any    `json:"reset_after"`
		} `json:"limits_progress"`
	}
	// 全套浏览器头（对齐网页端 init 请求）：裸 Authorization 会被 CF 拦 403
	if err := b.jsonFull(ctx, "POST", chatgptBase+"/conversation/init", credential, "/backend-api/conversation/init", initConversationBody(), &payload); err != nil {
		if errors.Is(err, ErrAuth) {
			return &Quota{AuthFailed: true}, nil
		}
		return nil, fmt.Errorf("quota probe: %w", err)
	}
	q := &Quota{}
	// limits_progress 取 image_gen 桶（对齐 image2api 与网页端抓包）
	for _, item := range payload.LimitsProgress {
		if item.FeatureName != "image_gen" {
			continue
		}
		if v := anyToInt(item.Remaining); v != nil {
			q.Remaining = v
			if t := parseResetAfter(item.ResetAfter); t != nil {
				q.ResetAfter = t
			}
		}
		break
	}
	return q, nil
}

// parseResetAfter 解析 limits_progress 的 reset_after：ISO 时间串或 unix 秒
func parseResetAfter(v any) *time.Time {
	switch s := v.(type) {
	case string:
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return &t
		}
	case float64:
		if s > 0 {
			t := time.Unix(int64(s), 0)
			return &t
		}
	}
	return nil
}

// DefaultResetAt 恢复时间缺失时兜底：次日同时刻（对齐 image2api）
func (q *Quota) DefaultResetAt() time.Time {
	if q.ResetAfter != nil {
		return *q.ResetAfter
	}
	return time.Now().Add(24 * time.Hour)
}

func anyToInt(v any) *int {
	switch n := v.(type) {
	case float64:
		i := int(n)
		return &i
	case int:
		return &n
	case int64:
		i := int(n)
		return &i
	default:
		return nil
	}
}
