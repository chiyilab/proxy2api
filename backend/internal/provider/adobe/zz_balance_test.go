package adobe

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveBalance:查账号剩余配额——408 可能是 partner 额度打满后的伪装。
func TestLiveBalance(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	ex, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	bal, err := c.FetchCreditsBalance(ctx, ex.AccessToken)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	for k, v := range bal {
		t.Logf("  %v = %v", k, v)
	}
}
