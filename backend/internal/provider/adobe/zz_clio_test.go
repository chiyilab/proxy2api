package adobe

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveClioDirect:不铸 arp,直接走 firefly-clio-imaging 原生通道——
// 真实 App 截获的 200 配方(无 arp/nonce)。3p 宕机期间唯一能出图的路。
func TestLiveClioDirect(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	ex, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	data, meta, err := c.GenerateImage(ctx, ex.AccessToken, "", CredCookie(string(raw)), "gpt-image-2.5-flare", "a red apple", "1:1", "2K", nil, true)
	if err != nil {
		t.Fatalf("clio gen: %v", err)
	}
	t.Logf("OK bytes=%d meta=%v", len(data), meta)
	if len(data) < 10000 {
		t.Fatalf("too small")
	}
}
