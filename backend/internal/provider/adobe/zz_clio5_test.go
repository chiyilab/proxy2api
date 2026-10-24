package adobe

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveClioImage5:clio-imaging 通道打 image5 modelVersion——
// 成功的话 image5 也不再需要 arp。
func TestLiveClioImage5(t *testing.T) {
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
	data, meta, err := c.GenerateImage(ctx, ex.AccessToken, "", CredCookie(string(raw)), "clio@image5", "a red apple", "1:1", "2K", nil, true)
	if err != nil {
		t.Fatalf("clio image5: %v", err)
	}
	t.Logf("OK bytes=%d ver=%v", len(data), meta["version"])
}
