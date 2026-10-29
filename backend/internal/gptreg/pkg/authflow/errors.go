package authflow

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// Result 一次注册的凭证结果（对应上游 AuthResult）。
type Result struct {
	Email        string `json:"email"`
	Password     string `json:"password,omitempty"`
	SessionToken string `json:"session_token,omitempty"`
	AccessToken  string `json:"access_token,omitempty"`
	DeviceID     string `json:"device_id,omitempty"`
	CSRFToken    string `json:"csrf_token,omitempty"`
	IDToken      string `json:"id_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	CookieHeader string `json:"cookie_header,omitempty"`
	TOTPSecret   string `json:"totp_secret,omitempty"`
}

// IsValid 与上游一致：session_token + access_token 齐才算有效。
func (r *Result) IsValid() bool {
	return r.SessionToken != "" && r.AccessToken != ""
}

// HasPartial 至少拿到一个凭证（流程中断时仍值得保存）。
func (r *Result) HasPartial() bool {
	return r.SessionToken != "" || r.AccessToken != "" || r.RefreshToken != "" || r.IDToken != ""
}

// Kind 错误分类，供 CLI/上层翻译成可读结果。
type Kind string

const (
	KindUnknown         Kind = "unknown"
	KindNetwork         Kind = "network" // 网络/TLS/超时
	KindWarmup          Kind = "warmup"  // 未拿到 oai-did（CF 拦截/出口问题）
	KindInvalidState    Kind = "invalid_state"
	KindRateLimited     Kind = "rate_limited"
	KindBlocked         Kind = "blocked"
	KindEmailRegistered Kind = "email_registered"
	KindOTP             Kind = "otp" // 验证码错误/超时
	KindDisallowed      Kind = "registration_disallowed"
	KindPhoneRequired   Kind = "phone_required" // add-phone 风控
	KindPoW             Kind = "pow"
	KindUnexpected      Kind = "unexpected" // 非 200 / 流程意外
)

// FlowError 带分类的流程错误。
type FlowError struct {
	Kind    Kind
	Message string
	HTTP    int
	Body    string
}

func (e *FlowError) Error() string {
	msg := fmt.Sprintf("[%s] %s", e.Kind, e.Message)
	if e.HTTP != 0 {
		msg += fmt.Sprintf(" (http %d)", e.HTTP)
	}
	if e.Body != "" {
		msg += " | " + e.Body
	}
	return msg
}

func flowErr(kind Kind, format string, args ...any) *FlowError {
	return &FlowError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

func flowErrf(resp *Resp, kind Kind, format string, args ...any) *FlowError {
	e := flowErr(kind, format, args...)
	if resp != nil {
		e.HTTP = resp.StatusCode
		e.Body = truncate(resp.Text(), 260)
	}
	return e
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// wrapErr 把普通 error 转成分类错误（已是 FlowError 原样返回）。
func wrapErr(kind Kind, err error) error {
	if err == nil {
		return nil
	}
	var fe *FlowError
	if asFlowError(err, &fe) {
		return err
	}
	if isTLSTransient(err) {
		return flowErr(KindNetwork, "%v", err)
	}
	return flowErr(kind, "%v", err)
}

func asFlowError(err error, target **FlowError) bool {
	if fe, ok := err.(*FlowError); ok {
		*target = fe
		return true
	}
	return false
}

func decodeBase64URL(s string) ([]byte, error) {
	if b, err := base64.URLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawURLEncoding.DecodeString(s)
}

var _ = strings.TrimSpace
