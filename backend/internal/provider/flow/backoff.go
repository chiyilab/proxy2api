package flow

import (
	"context"
	"errors"
	"log"
	"time"
)

// submitWithBackoff 提交视频生成；遇到上游风控（UNUSUAL_ACTIVITY / TOO_MUCH_TRAFFIC）
// 退避重试，而不是直接把账号判死。
func submitWithBackoff(ctx context.Context, c *ProtoClient, projectID, prompt, modelKey, aspect, token, sessionID string) ([]string, error) {
	delays := []time.Duration{45 * time.Second, 120 * time.Second}
	var lastErr error
	for attempt := 0; ; attempt++ {
		ids, err := c.SubmitVideo(ctx, projectID, prompt, modelKey, aspect, token, sessionID)
		if err == nil {
			return ids, nil
		}
		lastErr = err
		throttled := errors.Is(err, ErrUnusualActivity) || errors.Is(err, ErrTooMuchTraffic)
		if !throttled || attempt >= len(delays) {
			break
		}
		log.Printf("[flow] 上游风控（%v），%s 后重试第 %d 次", err, delays[attempt], attempt+1)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delays[attempt]):
		}
	}
	if errors.Is(lastErr, ErrUnusualActivity) {
		return nil, errors.New("账号被 Google 临时风控（PUBLIC_ERROR_UNUSUAL_ACTIVITY）：稍后再试即可，账号本身没有失效；短时间内反复登录/生成会加重风控")
	}
	if errors.Is(lastErr, ErrTooMuchTraffic) {
		return nil, errors.New("上游提示频次超限（TOO_MUCH_TRAFFIC）：降低并发或稍后再试")
	}
	return nil, lastErr
}
