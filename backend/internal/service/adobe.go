package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cyi-cc/vivid2api/backend/internal/config"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/adobe"
)

// Adobe 全局 adobe 门面:每号一条 warm sherlock VM(ARP 会话按号隔离),
// access token 内存缓存,cookie 本身是凭据不落库回写。
var (
	adobePool     *adobe.Pool
	adobePoolOnce sync.Once
)

func Adobe() *adobe.Pool {
	adobePoolOnce.Do(func() {
		adobePool = adobe.NewPool("")
	})
	return adobePool
}

// AdobeWorkDir 共享缓存目录(sherlock.min.js 全号共用;会话本身在内存里按号隔离)
func AdobeWorkDir(cfg *config.Config) string {
	return filepath.Join(filepath.Dir(cfg.SQLitePath), "adobe")
}

// adobeDailyQuota 每号每日图像额度;用完 limited,次日 8 点(Asia/Shanghai)重置。
const adobeDailyQuota = 3

var adobeResetTZ = func() *time.Location {
	l, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return l
}()

// NextAdobeReset 下一个 Asia/Shanghai 08:00。
func NextAdobeReset() time.Time {
	now := time.Now().In(adobeResetTZ)
	next := time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, adobeResetTZ)
	if !now.Before(next) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// ProbeAdobe 导入/巡检探测:cookie 换 token → 账号资料 → 积分余额。
// 返回 (状态, 备注, 显示名, 日额度)。日额度 = min(3, 上游剩余) —— 上游报 0
// 直接 limited,按次日 8 点恢复。
func ProbeAdobe(ctx context.Context, cookie, proxy string) (status, note, name string, quota int64) {
	res, err := Adobe().Probe(ctx, cookie, proxy)
	if err != nil {
		msg := err.Error()
		switch {
		case errors.Is(err, adobe.ErrAuth), errors.Is(err, adobe.ErrAdobeCookieEmpty),
			strings.Contains(msg, "ims_sid"), strings.Contains(msg, "anonymous"),
			strings.Contains(msg, "upstream 4"):
			return "failed", "凭据失效(cookie 换 token 被拒)", "", 0
		default:
			return "failed", "探测失败: " + msg, "", 0
		}
	}
	name = res.Email
	if name == "" {
		name = res.DisplayName
	}
	quota = adobeDailyQuota
	if res.RemainingKnown && int64(res.Remaining) < quota {
		quota = int64(res.Remaining)
	}
	note = "adobe 日额度 3"
	if res.Plan != "" {
		note += " plan=" + res.Plan
	}
	if quota <= 0 {
		return "limited", "上游积分耗尽,次日8点恢复", name, 0
	}
	return "normal", note, name, quota
}

// AdobeClassify 解析生成错误:
//
//	"auth"  凭据失效/无权益/连续408判死 → failed
//	"daily" 上游额度耗尽 → limited 附次日8点恢复
//	"fatal" 终态(内容审核/参数) → 直接透传
//	"retry" 可换号重试
func AdobeClassify(err error) (kind string, resetAt int64) {
	switch {
	case errors.Is(err, adobe.ErrNotEntitled), errors.Is(err, adobe.ErrAuth):
		return "auth", 0
	case errors.Is(err, adobe.ErrQuotaExhausted):
		return "daily", NextAdobeReset().Unix()
	case errors.Is(err, adobe.ErrContentRejected):
		return "fatal", 0
	case errors.Is(err, adobe.ErrARPDead), errors.Is(err, adobe.ErrRateLimited), errors.Is(err, adobe.ErrTemporaryUpstream),
		errors.Is(err, adobe.ErrDeadUpstream), errors.Is(err, adobe.ErrSession408):
		return "retry", 0
	}
	return "retry", 0
}

// adobeRetryable 供 testRun 使用:终态/凭据类不换号
func adobeRetryable(err error) bool {
	kind, _ := AdobeClassify(err)
	return kind == "retry"
}
