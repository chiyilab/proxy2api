// Package codeprovider 定义注册流程的收码接口及实现。
//
// 与 Regert888/gpt-auto-register 的 MailProvider 对应，但只保留注册流程
// 真正用到的最小切面：等待一封邮件的验证码。邮箱地址由调用方（CLI）事先提供，
// 本包不做号池/建邮箱等管理。
package codeprovider

import (
	"context"
	"time"
)

// Provider 等待一封发到 email 的 OTP 邮件并返回验证码。
// issuedAfter 是"邮件发出时间"：实现应尽量只认该时间之后到达的邮件，
// 避免把上一轮旧验证码当成本轮新码（上游 wait_for_otp 的同口径）。
type Provider interface {
	// WaitForOTP 阻塞直到拿到验证码或 ctx 取消/超时。
	WaitForOTP(ctx context.Context, email string, issuedAfter time.Time) (string, error)
}

// ErrTimeout 表示等待验证码超时。
var ErrTimeout = errTimeout{}

type errTimeout struct{}

func (errTimeout) Error() string { return "等待验证码超时" }
