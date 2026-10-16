package provider

import (
	"context"
	"errors"
	"time"
)

// uploadRetryDelays 素材传输重试间隔：第 2 次前等 10s、第 3 次前等 30s，
// 错开十几秒的断流窗口。
var uploadRetryDelays = []time.Duration{10 * time.Second, 30 * time.Second}

// RetryUpload 素材传输（参考图上传/成片下载类裸 HTTP 操作）重试：共 3 次，
// 间隔固定 10s → 30s。默认只在 ErrTemporary 上重试，鉴权/审核/参数错误
// 立即冒泡。
func RetryUpload[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	return RetryUploadIf(ctx, func(err error) bool {
		return errors.Is(err, ErrTemporary)
	}, fn)
}

// RetryUploadIf 同上，retryable 决定哪些错误值得重试（供使用自有错误
// 哨兵的 provider 传入本地判定）。
func RetryUploadIf[T any](ctx context.Context, retryable func(error) bool, fn func() (T, error)) (T, error) {
	var zero T
	var lastErr error
	for attempt := 0; attempt <= len(uploadRetryDelays); attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(uploadRetryDelays[attempt-1])
			select {
			case <-ctx.Done():
				timer.Stop()
				return zero, ctx.Err()
			case <-timer.C:
			}
		}
		out, err := fn()
		if err == nil {
			return out, nil
		}
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if !retryable(err) {
			return zero, err
		}
		lastErr = err
	}
	return zero, lastErr
}

// RetryUploadErr 无返回值版本。
func RetryUploadErr(ctx context.Context, fn func() error) error {
	_, err := RetryUpload[struct{}](ctx, func() (struct{}, error) {
		return struct{}{}, fn()
	})
	return err
}
