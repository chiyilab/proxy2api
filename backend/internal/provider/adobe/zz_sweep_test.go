package adobe

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestSweepCookies(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	files := []string{
		`F:\image2api\_tmp_cookie_ui_live_trim.txt`,
		`F:\image2api\_tmp_cookie_acc1b.txt`,
		`F:\image2api\_tmp_cookie_rott.txt`,
		`F:\image2api\_tmp_cookie3.txt`,
		`F:\image2api\_tmp_cookie_fresh.txt`,
		`F:\image2api\_tmp_cookie_dev40bind.txt`,
		`F:\image2api\_tmp_cookie_fab2bind.txt`,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Logf("%s: read err", f)
			continue
		}
		res, err := c.ExchangeCookie(ctx, string(raw))
		if err != nil {
			t.Logf("%s: %v", f, err)
			continue
		}
		claims := decodeJWTPayload(res.AccessToken)
		t.Logf("%s: OK uid=%v client=%v", f, claims["user_id"], claims["client_id"])
	}
}
