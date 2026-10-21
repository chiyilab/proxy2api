package adobe

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestLiveCredits(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Fatalf("read cookie: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	res, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	bal, err := c.FetchCreditsBalance(ctx, res.AccessToken)
	if err != nil {
		t.Fatalf("credits: %v", err)
	}
	t.Logf("credits: %v", bal)
}
