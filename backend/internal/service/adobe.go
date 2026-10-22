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
// cred 形态:
//   - cookie 头串(含 ims_sid)—— 直接使用
//   - susi|email|password|msclient|msrefresh(|cookie)—— 邮箱密码登录,
//     第六段是上次签出的 cookie;登录/刷新后 newCred 带回写后的新凭据
//
// 返回 (状态, 备注, 显示名, 日额度, 新凭据)。日额度 = min(3, 上游剩余)。
func ProbeAdobe(ctx context.Context, cred, proxy string) (status, note, name string, quota int64, newCred string) {
	cookie, susi, loginErr := adobeCredCookie(ctx, cred, proxy)
	if susi != nil && loginErr != nil {
		return "failed", "susi 登录失败: " + loginErr.Error(), "", 0, ""
	}
	res, err := Adobe().Probe(ctx, cookie, proxy)
	if err != nil && susi != nil && (errors.Is(err, adobe.ErrAuth) || errors.Is(err, adobe.ErrAdobeCookieEmpty) ||
		strings.Contains(err.Error(), "ims_sid") || strings.Contains(err.Error(), "anonymous")) {
		// 存量 cookie 失效 → susi 重登换新 cookie
		var nerr error
		cookie, nerr = susiSignin(ctx, susi, proxy)
		if nerr != nil {
			return "failed", "cookie 失效且 susi 重登失败: " + nerr.Error(), "", 0, ""
		}
		newCred = susi.cred(cookie)
		res, err = Adobe().Probe(ctx, cookie, proxy)
	}
	if err != nil {
		msg := err.Error()
		switch {
		case errors.Is(err, adobe.ErrAuth), errors.Is(err, adobe.ErrAdobeCookieEmpty),
			strings.Contains(msg, "ims_sid"), strings.Contains(msg, "anonymous"),
			strings.Contains(msg, "upstream 4"):
			return "failed", "凭据失效(cookie 换 token 被拒)", "", 0, newCred
		default:
			return "failed", "探测失败: " + msg, "", 0, newCred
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
	if susi != nil && newCred == "" {
		newCred = susi.cred(cookie)
	}
	if quota <= 0 {
		return "limited", "上游积分耗尽,次日8点恢复", name, 0, newCred
	}
	return "normal", note, name, quota, newCred
}

// susiCred susi| 凭据的解析形态。
type susiCred struct {
	Email, Password     string
	MSClient, MSRefresh string
}

// cred 生成写回后的凭据行:susi|email|pw|client|refresh|cookie
func (s *susiCred) cred(cookie string) string {
	return "susi|" + s.Email + "|" + s.Password + "|" + s.MSClient + "|" + s.MSRefresh + "|" + cookie
}

// adobeCredCookie 解 cred → cookie。返回解析出的 susi 凭据(非 susi 行时 nil)
// 与直接可用的 cookie(susi 行且第六段已含 ims_sid cookie 时直接复用)。
func adobeCredCookie(ctx context.Context, cred, proxy string) (cookie string, susi *susiCred, err error) {
	cred = strings.TrimSpace(cred)
	if !strings.HasPrefix(cred, "susi|") {
		return cred, nil, nil
	}
	parts := strings.Split(cred, "|")
	if len(parts) < 5 {
		return "", nil, errors.New("susi 凭据格式: susi|email|password|msclient|msrefresh(|cookie)")
	}
	s := &susiCred{Email: parts[1], Password: parts[2], MSClient: parts[3], MSRefresh: parts[4]}
	if len(parts) >= 6 && strings.Contains(parts[5], "ims_sid=") {
		// 上次签出的 cookie 先用 —— 失效了外层会重登
		return parts[5], s, nil
	}
	cookie, err = susiSignin(ctx, s, proxy)
	if err != nil {
		return "", s, err
	}
	return cookie, s, nil
}

// susiSignin 跑 susi 登录流 —— 有 ms refresh token 就走 Outlook 拉验证码 MFA。
func susiSignin(ctx context.Context, s *susiCred, proxy string) (string, error) {
	opts := adobe.SusiOptions{Email: s.Email, Password: s.Password, Proxy: proxy}
	if s.MSClient != "" && s.MSRefresh != "" {
		mail := &adobe.OutlookMail{Email: s.Email, ClientID: s.MSClient, RefreshToken: s.MSRefresh, Proxy: proxy}
		opts.MailCode = func(cctx context.Context, sentAt time.Time) (string, error) {
			return mail.PollAdobeCode(cctx, sentAt, 90*time.Second, nil)
		}
	}
	return adobe.SusiSignin(ctx, opts)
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
