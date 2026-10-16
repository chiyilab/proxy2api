package provider

import (
	"errors"
	"fmt"
	"time"
)

var (
	ErrAuth                = errors.New("provider credential invalid")
	ErrCreditsInsufficient = errors.New("provider credits insufficient")
	ErrRateLimited         = errors.New("provider rate limited")
	// ErrRiskLimited marks an upstream risk-control block (legacy Felo 402
	// free_user_image_agent_insufficient). It is not an auth failure and must
	// not trigger re-login; the account is retired for manual review.
	ErrRiskLimited   = errors.New("provider risk-limited")
	ErrContentPolicy = errors.New("provider content policy rejection")
	ErrTemporary     = errors.New("provider temporary error")
	ErrTimeout       = errors.New("provider operation timed out")
)

// RateLimitError preserves an upstream reset time without coupling callers to
// an individual provider's response schema.
type RateLimitError struct {
	Reason  string
	ResetAt *time.Time
}

func (e *RateLimitError) Error() string {
	if e.ResetAt != nil {
		return fmt.Sprintf("%v: %s (resets at %s)", ErrRateLimited, e.Reason, e.ResetAt.UTC().Format(time.RFC3339))
	}
	return fmt.Sprintf("%v: %s", ErrRateLimited, e.Reason)
}

func (e *RateLimitError) Unwrap() error { return ErrRateLimited }

// UserError 面向用户的错误：Error() 即展示文案，Unwrap 保留类型哨兵，
// 调用方仍以 errors.Is 驱动重试/退款/换号等控制流，展示层直接透传文本。
type UserError struct {
	Sentinel error
	Msg      string
}

func (e *UserError) Error() string { return e.Msg }
func (e *UserError) Unwrap() error { return e.Sentinel }
