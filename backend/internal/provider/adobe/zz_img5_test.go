package adobe

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveImage5 原生 Firefly Image 5 通道实测 —— 3p 限的账号它可能照过。
func TestLiveImage5(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	tokRaw, err := os.ReadFile(`F:\_tok.txt`)
	if err != nil {
		t.Skip("no tok")
	}
	token := strings.TrimSpace(string(tokRaw))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	// cookie arp 足够 —— image5 也要 forter arp；没有 cookie 时用刚铸的 VM arp
	arp := ARPFromCookie(os.Getenv("ADOBE_TEST_SEED"))
	if arp == "" {
		if b, rerr := os.ReadFile(`F:\_vm_arp.txt`); rerr == nil {
			arp = strings.TrimSpace(string(b))
			t.Logf("use vm arp len=%d", len(arp))
		}
	}
	data, meta, gerr := c.GenerateImage(ctx, token, arp, os.Getenv("ADOBE_TEST_SEED"), "firefly-image-5", "a red apple on a table", "1:1", "1K", nil, true)
	if gerr != nil {
		t.Fatalf("image5: %v", gerr)
	}
	b, _ := json.Marshal(meta)
	t.Logf("OK bytes=%d meta=%s", len(data), clip(b, 400))
	_ = os.WriteFile(`F:\_img5_out.png`, data, 0o644)
}
