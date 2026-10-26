package flow

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestZZMint(t *testing.T) {
	if os.Getenv("FLOW_LIVE") != "1" {
		t.Skip()
	}
	c, err := NewProtoClient(os.Getenv("GOOGLE_COOKIE"), "", "socks5://127.0.0.1:7897")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	info, err := c.Bootstrap(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("signedOut=%v loginURL=%.100s", info.SignedOut, info.LoginURL)
	err = c.MintSession(ctx, info)
	t.Logf("mint err=%v", err)
	t.Logf("rotated %d cookies:", len(c.RotatedCookies()))
	names := map[string]bool{}
	for _, rc := range c.RotatedCookies() {
		n := rc.Header
		for i, ch := range n {
			if ch == '=' {
				n = n[:i]
				break
			}
		}
		names[n] = true
	}
	t.Logf("cookie names: %v", names)
	hasOSID := false
	for _, pair := range splitCookie(c.CookieHeader()) {
		if pair != "" && (len(pair) > 5 && pair[:5] == "OSID=") {
			hasOSID = true
		}
	}
	t.Logf("hasOSID=%v", hasOSID)
	info2, err := c.Bootstrap(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("after mint: signedOut=%v", info2.SignedOut)
}

func splitCookie(h string) []string {
	var out []string
	cur := ""
	for _, ch := range h {
		if ch == ';' {
			out = append(out, cur)
			cur = ""
		} else {
			cur += string(ch)
		}
	}
	out = append(out, cur)
	return out
}
