package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cyi-cc/vivid2api/backend/internal/config"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/aistudio"
	"github.com/cyi-cc/vivid2api/backend/internal/store"
)

// AIStudioClient 全局 aistudio 门面:VM 池按账号常驻,cookie 轮转实时回写库。
var (
	aiClient     *aistudio.Client
	aiClientOnce sync.Once
)

// AIStudio 返回共享门面,cb 把合并过 Set-Cookie 的最新凭据密文写回库。
func AIStudio(q *store.Queries, secret string) *aistudio.Client {
	aiClientOnce.Do(func() {
		aiClient = aistudio.NewClient(func(accountID int64, cookiesJSON []byte) {
			if len(cookiesJSON) == 0 {
				return
			}
			// StorageCookies 导出的是 cookies 数组,包成 storage state
			wrapped := `{"cookies":` + string(cookiesJSON) + `}`
			enc, err := EncryptKey(secret, wrapped)
			if err != nil {
				return
			}
			_, _ = q.SetAccountCredential(context.Background(), store.SetAccountCredentialParams{
				Credential: enc, ID: accountID, Provider: "aistudio",
			})
		})
	})
	return aiClient
}

// AIStudioWorkDir 账户指纹/WAA 解释器缓存目录(跟 sqlite 同目录)
func AIStudioWorkDir(cfg *config.Config, accountID int64) string {
	return filepath.Join(filepath.Dir(cfg.SQLitePath), "aistudio", fmt.Sprintf("%d", accountID))
}

// ProbeAIStudio 导入/巡检探测:不起 VM,首页+ListModels+权益层。
// 返回 (状态, 备注, 账号邮箱, 新凭据JSON)。
func ProbeAIStudio(ctx context.Context, storageJSON []byte, proxy string) (string, string, string, []byte) {
	res, err := aistudio.Probe(ctx, storageJSON, proxy)
	if err != nil {
		if errors.Is(err, aistudio.ErrAuth) {
			return "failed", "凭据失效(跳转登录页/鉴权拒绝)", "", nil
		}
		return "failed", "探测失败: " + err.Error(), "", nil
	}
	return "normal", "tier=" + res.Tier.String(), res.Email, res.StorageJSON
}

// RefreshAIStudioCookies 无流量保活:轻量重放官网导航,合并 Set-Cookie 轮转。
// 返回 (最新凭据 JSON, 账号邮箱, error);凭据失效返回 ErrAuth。
func RefreshAIStudioCookies(ctx context.Context, storageJSON []byte, proxy string) ([]byte, string, error) {
	return aistudio.RefreshCookies(ctx, storageJSON, proxy)
}

// RunAIStudioMaintenance 巡检:limited 号到点(太平洋零点)探测恢复;
// normal 号每 30 分钟做一次轻量 cookie 续期。每分钟 tick。
func RunAIStudioMaintenance(ctx context.Context, q *store.Queries, secret string) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	lastRefresh := map[int64]time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		accounts, err := q.ListProviderAccounts(ctx)
		if err != nil {
			continue
		}
		// aistudio 全程直连(会话绑出口 IP,异地探测触发 cookie 轮转);
		// adobe 探测走全局 upstream_proxy。
		proxy, _ := ResolveUpstreamProxy(ctx, q)
		for _, a := range accounts {
			if ctx.Err() != nil {
				return
			}
			// adobe:到重置点(Asia/Shanghai 8:00)重探测并回补日额度 3。
			// normal 号额度归零后靠 dispatch 过滤停摆,巡检统一按 reset_at 补。
			if a.Provider == "adobe" {
				if a.Status == "failed" || a.QuotaResetAt == nil || *a.QuotaResetAt > time.Now().Unix() {
					continue
				}
				cred, err := DecryptAccount(secret, a)
				if err != nil {
					continue
				}
				pctx := ctx
				if strings.HasPrefix(strings.TrimSpace(cred), "susi|") {
					var cancel2 context.CancelFunc
					pctx, cancel2 = context.WithTimeout(context.Background(), 4*time.Minute)
					defer cancel2()
				}
				status, note, name, quota, newCred := ProbeAdobe(pctx, cred, proxy)
				if newCred != "" {
					if enc, eerr := EncryptKey(secret, newCred); eerr == nil {
						_, _ = q.SetAccountCredential(ctx, store.SetAccountCredentialParams{Credential: enc, ID: a.ID, Provider: "adobe"})
					}
				}
				if name != "" && strings.HasPrefix(a.Name, "adobe-") {
					_, _ = q.SetAccountName(ctx, store.SetAccountNameParams{Name: name, ID: a.ID})
				}
				switch status {
				case "normal":
					next := NextAdobeReset().Unix()
					_, _ = q.RecoverAccount(ctx, a.ID)
					_ = q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "normal", Note: note + " · 日额度已重置", ID: a.ID})
					_, _ = q.SyncAccountQuota(ctx, store.SyncAccountQuotaParams{QuotaRemaining: &quota, QuotaResetAt: &next, ID: a.ID, Provider: "adobe"})
				case "failed":
					_ = q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "failed", Note: note, ID: a.ID})
				default:
					// 探测异常但非凭据问题:一小时后再试(保留原剩余额度)
					next := time.Now().Add(time.Hour).Unix()
					_, _ = q.SyncAccountQuota(ctx, store.SyncAccountQuotaParams{QuotaRemaining: a.QuotaRemaining, QuotaResetAt: &next, ID: a.ID, Provider: "adobe"})
				}
				continue
			}
			if a.Provider != "aistudio" {
				continue
			}
			// limited:到 reset 点才重新探测(太平洋零点,美国日界线)
			if a.Status == "limited" {
				if a.QuotaResetAt != nil && *a.QuotaResetAt > time.Now().Unix() {
					continue
				}
				cred, err := DecryptAccount(secret, a)
				if err != nil {
					continue
				}
				// 到点先续签（RotateCookies + ListModels 验签），再决定放不放回池。
				// 续签仍 ErrAuth 就继续冷却，别一次 401 就永久判死。
				fresh := []byte(cred)
				if f, _, rerr := RefreshAIStudioCookies(ctx, []byte(cred), ""); rerr == nil {
					fresh = f
					if enc, eerr := EncryptKey(secret, string(f)); eerr == nil {
						_, _ = q.SetAccountCredential(ctx, store.SetAccountCredentialParams{Credential: enc, ID: a.ID, Provider: "aistudio"})
					}
				} else if errors.Is(rerr, aistudio.ErrAuth) {
					next := time.Now().Add(30 * time.Minute).Unix()
					_, _ = q.MarkAccountLimited(ctx, store.MarkAccountLimitedParams{
						QuotaResetAt: &next, Note: "登录态失效，30 分钟后再续签", ID: a.ID, Provider: "aistudio"})
					continue
				}
				status, note, email, newCred := ProbeAIStudio(ctx, fresh, "")
				if email != "" && strings.HasPrefix(a.Name, "aistudio-") {
					_, _ = q.SetAccountName(ctx, store.SetAccountNameParams{Name: email, ID: a.ID})
				}
				if newCred != nil {
					if enc, err := EncryptKey(secret, string(newCred)); err == nil {
						_, _ = q.SetAccountCredential(ctx, store.SetAccountCredentialParams{Credential: enc, ID: a.ID, Provider: "aistudio"})
					}
				}
				switch status {
				case "normal":
					_, _ = q.RecoverAccount(ctx, a.ID)
					_ = q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "normal", Note: note, ID: a.ID})
				case "failed":
					// 还是不行就继续冷却，30 分钟后再试，不判死。
					next := time.Now().Add(30 * time.Minute).Unix()
					_, _ = q.MarkAccountLimited(ctx, store.MarkAccountLimitedParams{
						QuotaResetAt: &next, Note: note + " · 30 分钟后再试", ID: a.ID, Provider: "aistudio"})
				default:
					// 探测仍异常但非凭据问题:推一小时后再试
					next := time.Now().Add(time.Hour).Unix()
					_, _ = q.SyncAccountQuota(ctx, store.SyncAccountQuotaParams{QuotaRemaining: a.QuotaRemaining, QuotaResetAt: &next, ID: a.ID, Provider: "aistudio"})
				}
				continue
			}
			// normal:30 分钟续期一次 cookie(flow2api 式协议重放)。
			// failed 号也不能永久放弃：按冷却点重试续签，Google 会话常常过一阵能续上。
			if a.RunningCount > 0 {
				continue
			}
			if a.Status == "failed" {
				if a.QuotaResetAt != nil && *a.QuotaResetAt > time.Now().Unix() {
					continue
				}
			} else {
				if a.Status != "normal" {
					continue
				}
				if t, ok := lastRefresh[a.ID]; ok && time.Since(t) < 30*time.Minute {
					continue
				}
			}
			lastRefresh[a.ID] = time.Now()
			cred, err := DecryptAccount(secret, a)
			if err != nil {
				continue
			}
			fresh, email, err := RefreshAIStudioCookies(ctx, []byte(cred), "")
			if err != nil {
				if errors.Is(err, aistudio.ErrAuth) {
					// 一次 401 不等于号死了：冷却 30 分钟，下一轮继续续签；
					// 期间可通过“重新导入/手动探测”立即恢复。
					next := time.Now().Add(30 * time.Minute).Unix()
					_, _ = q.MarkAccountLimited(ctx, store.MarkAccountLimitedParams{
						QuotaResetAt: &next, Note: "登录态失效，30 分钟后再续签", ID: a.ID, Provider: "aistudio"})
				}
				continue
			}
			if email != "" && strings.HasPrefix(a.Name, "aistudio-") {
				_, _ = q.SetAccountName(ctx, store.SetAccountNameParams{Name: email, ID: a.ID})
			}
			if enc, err := EncryptKey(secret, string(fresh)); err == nil {
				_, _ = q.SetAccountCredential(ctx, store.SetAccountCredentialParams{Credential: enc, ID: a.ID, Provider: "aistudio"})
			}
			// failed 号续签成功后必须再探一次，确认真的活了才放回池。
			if a.Status == "failed" {
				status, note, pemail, newCred := ProbeAIStudio(ctx, fresh, "")
				if pemail != "" && strings.HasPrefix(a.Name, "aistudio-") {
					_, _ = q.SetAccountName(ctx, store.SetAccountNameParams{Name: pemail, ID: a.ID})
				}
				if newCred != nil {
					if enc, eerr := EncryptKey(secret, string(newCred)); eerr == nil {
						_, _ = q.SetAccountCredential(ctx, store.SetAccountCredentialParams{Credential: enc, ID: a.ID, Provider: "aistudio"})
					}
				}
				if status == "normal" {
					_, _ = q.RecoverAccount(ctx, a.ID)
					_ = q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "normal", Note: note, ID: a.ID})
				} else {
					next := time.Now().Add(30 * time.Minute).Unix()
					_, _ = q.MarkAccountLimited(ctx, store.MarkAccountLimitedParams{
						QuotaResetAt: &next, Note: note + " · 30 分钟后再试", ID: a.ID, Provider: "aistudio"})
				}
			}
		}
	}
}

// AIStudioClassify 解析生成错误:
//
//	"auth"   凭据失效 → 判死
//	"daily"  日限额 → limited 附太平洋零点恢复时间
//	"retry"  可换号重试(分钟限额/临时错误)
//	"fatal"  终态错误(参数/审核等),直接返回
func AIStudioClassify(err error) (kind string, resetAt int64) {
	if errors.Is(err, aistudio.ErrAuth) {
		return "auth", 0
	}
	if cd, ok := aistudio.QuotaCooldownForError(err, time.Now()); ok {
		if cd.Kind == "每日限额" || cd.Kind == "无配额" {
			return "daily", cd.Until.Unix()
		}
		return "retry", 0
	}
	var rpcErr *aistudio.RPCError
	if errors.As(err, &rpcErr) {
		// 429 但无法细分 → 当短期限额换号;5xx 临时故障换号
		if rpcErr.StatusCode == 429 || rpcErr.StatusCode >= 500 {
			return "retry", 0
		}
		return "fatal", 0
	}
	return "retry", 0
}

// aistudioRetryable 供 testRun 使用:终态/凭据类不换号
func aistudioRetryable(err error) bool {
	kind, _ := AIStudioClassify(err)
	return kind == "retry"
}

// aistudioQuota 命中上游限额冷却语义(429/RESOURCE_EXHAUSTED/限额文案)
func aistudioQuota(err error) bool {
	_, ok := aistudio.QuotaCooldownForError(err, time.Now())
	return ok
}
