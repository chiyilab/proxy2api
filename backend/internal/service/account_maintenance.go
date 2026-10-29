package service

import (
	"context"
	"log"
	"time"

	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/provider/chatgpt"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// RunQuotaMaintenance 周期巡检 status=limited 的 OpenAI 账号：配额恢复即
// 自动回池，凭据失效判死；到 reset_at 之前跳过不浪费探测。对齐老 vividai
// RunOpenAIQuotaMaintenance（原跑在 maintainer 进程，v2 收进 server）。
func RunQuotaMaintenance(ctx context.Context, db *platform.DB, secret, proxy string) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	recoverLimitedAccounts(ctx, db, secret, proxy)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			recoverLimitedAccounts(ctx, db, secret, proxy)
		}
	}
}

func recoverLimitedAccounts(ctx context.Context, db *platform.DB, secret, proxy string) {
	// proxy 形参是启动时的快照,改在巡检时实时取 settings 里的最新值,
	// 与生成面共用同一条上游出口。
	resolveProxy, _ := ResolveUpstreamProxy(ctx, db.Q)
	if resolveProxy == "" {
		resolveProxy = proxy
	}
	all, err := db.Q.ListProviderAccounts(ctx)
	if err != nil {
		log.Printf("quota: list accounts failed: %v", err)
		return
	}
	// limited 之外还要覆盖 normal + 额度 0：本地成功调用会把 quota_remaining
	// 减到 0 但不翻状态，不主动巡检就永远不会回池。
	accounts := make([]store.ProviderAccount, 0)
	for _, a := range all {
		if a.Provider != "openai" {
			continue
		}
		if a.Status == "limited" || (a.Status == "normal" && a.QuotaRemaining != nil && *a.QuotaRemaining == 0) {
			accounts = append(accounts, a)
		}
	}
	p := &chatgpt.Client{}
	for _, a := range accounts {
		if ctx.Err() != nil {
			return
		}
		// reset_at 未到点：等下轮，不在恢复期前反复打上游
		if a.QuotaResetAt != nil && *a.QuotaResetAt > time.Now().Unix() {
			continue
		}
		cred, err := DecryptAccount(secret, a)
		if err != nil {
			_ = db.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "failed", Note: "凭据解密失败，请重新导入", ID: a.ID})
			continue
		}
		quota, err := p.FetchQuota(ctx, cred, resolveProxy)
		if err != nil {
			continue // 网络/瞬断不处置，下轮再来
		}
		if quota.AuthFailed {
			_ = db.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "failed", Note: "凭据失效（登录态过期），请重新导入", ID: a.ID})
			continue
		}
		reset := quota.DefaultResetAt().Unix()
		if quota.Remaining != nil && *quota.Remaining > 0 {
			r := int64(*quota.Remaining)
			if _, err := db.Q.SyncAccountQuota(ctx, store.SyncAccountQuotaParams{QuotaRemaining: &r, QuotaResetAt: &reset, ID: a.ID, Provider: "openai"}); err == nil {
				_, _ = db.Q.RecoverAccount(ctx, a.ID)
			}
			continue
		}
		// 额度仍 0：保持 limited 等下一轮，刷新恢复时间，到点自动再探
		zero := int64(0)
		_, _ = db.Q.SyncAccountQuota(ctx, store.SyncAccountQuotaParams{QuotaRemaining: &zero, QuotaResetAt: &reset, ID: a.ID, Provider: "openai"})
		_ = db.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "limited", Note: "每日额度已用完，等待恢复", ID: a.ID})
	}
}
