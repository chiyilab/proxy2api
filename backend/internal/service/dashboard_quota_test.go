package service

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// 仪表盘额度只统计"可用"账号：额度未知算可用但单独计数，
// normal + 额度 0 视为已耗尽，不参与可用账号和额度求和。
func TestDashboardQuotaKnownUnknown(t *testing.T) {
	cfg := &config.Config{
		SQLitePath: filepath.Join(t.TempDir(), "test.db"),
		JWTSecret:  "test-jwt",
		DataSecret: "test-data-secret",
	}
	db := &platform.DB{Cfg: cfg}
	if err := db.New(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i, status := range []string{"normal", "normal", "normal", "limited"} {
		if err := db.Q.InsertProviderAccount(ctx, store.InsertProviderAccountParams{
			Provider: "openai", Name: fmt.Sprintf("a%d@x.com", i), Credential: "c",
			CredentialHash: fmt.Sprintf("hash-%d", i), Weight: 1, Concurrency: 1, Status: status,
		}); err != nil {
			t.Fatal(err)
		}
	}
	accounts, err := db.Q.ListProviderAccounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]store.ProviderAccount{}
	for _, a := range accounts {
		byName[a.Name] = a
	}
	// a0: normal + 额度未知；a1: normal + 0；a2: normal + 5；a3: limited + 0
	for name, q := range map[string]int64{"a1@x.com": 0, "a2@x.com": 5, "a3@x.com": 0} {
		a := byName[name]
		v := q
		status := a.Status
		if err := db.Q.SetAccountQuota(ctx, store.SetAccountQuotaParams{
			Status: status, Note: "", QuotaRemaining: &v, ID: a.ID,
		}); err != nil {
			t.Fatal(err)
		}
	}

	stats, err := (&DashboardSvc{DB: db}).Stats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.ActiveAccounts != 2 {
		t.Fatalf("active = %d, want 2 (unknown + 5)", stats.ActiveAccounts)
	}
	if stats.QuotaRemaining != 5 || stats.QuotaKnown != 1 || stats.QuotaUnknown != 1 {
		t.Fatalf("quota = %d known=%d unknown=%d, want 5/1/1",
			stats.QuotaRemaining, stats.QuotaKnown, stats.QuotaUnknown)
	}
	if stats.TotalAccounts != 4 {
		t.Fatalf("total = %d, want 4", stats.TotalAccounts)
	}
}
