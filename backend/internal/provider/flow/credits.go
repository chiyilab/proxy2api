package flow

import (
	"context"
	"errors"
)

// Credits 直连查 Flow 积分：batchexecute rpc=nzlxg（抓自 flow2api
// get_credits），payload 里第一个数值即 credits。不需要引擎。
func (c *ProtoClient) Credits(ctx context.Context) (int, error) {
	info, err := c.Bootstrap(ctx, "")
	if err != nil {
		return 0, err
	}
	// aistudio 导入的凭据没有 flow.google.com 的 OSID，bootstrap 会是
	// 登出页 → batchexecute 401。先跑 ServiceLogin osid 握手铸 OSID。
	if info.SignedOut {
		if err := c.MintSession(ctx, info); err != nil {
			return 0, err
		}
		if info, err = c.Bootstrap(ctx, ""); err != nil {
			return 0, err
		}
		if info.SignedOut {
			return 0, errors.New("flow: osid 握手后仍是登出态，凭据可能已失效")
		}
	}
	resp, err := c.CallRPC(ctx, info, "/projects", "nzlxg", []any{})
	if err != nil {
		return 0, err
	}
	frames, err := ParseBatchResponse(resp)
	if err != nil {
		return 0, err
	}
	payload, err := BatchPayload(frames, "nzlxg")
	if err != nil {
		return 0, err
	}
	if n, ok := firstNumber(payload); ok {
		return n, nil
	}
	return 0, errors.New("flow: credits 响应里没有数值")
}

// firstNumber 深度优先找第一个数值(credits 是 payload 首个数字)。
func firstNumber(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		return int(t), true
	case []any:
		for _, item := range t {
			if n, ok := firstNumber(item); ok {
				return n, true
			}
		}
	case map[string]any:
		for _, item := range t {
			if n, ok := firstNumber(item); ok {
				return n, true
			}
		}
	}
	return 0, false
}
