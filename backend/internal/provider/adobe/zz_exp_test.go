package adobe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
)

// TestLiveExpress3p:3p 通道用 projectx_webapp(Express)token 而非 clio ——
// 浏览器实测 3p 走的是 express 凭证。拿 warm cookie 里浏览器铸的 arp 一并验证。
func TestLiveExpress3p(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	c := NewClient("", proxy)
	ex, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	token := strings.TrimSpace(ex.ExpressToken)
	if token == "" {
		token = strings.TrimSpace(ex.AccessToken)
	}
	t.Logf("express tok len=%d cid=%v", len(token), decodeJWTPayload(token)["client_id"])
	_ = os.WriteFile(`F:\_etok.txt`, []byte(token), 0o644)

	// warm cookie 里的浏览器 arp 或新铸 VM arp
	arp := ARPFromCookie(string(raw))
	if arp == "" {
		src, _ := NewPool("").sherlockSource()
		t0 := time.Now()
		_, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
			SherlockJS: src, SeedCookies: string(raw), PageURL: "https://firefly.adobe.com/",
			ClientID: clioClientID, UserAgent: sherlockUA, Proxy: proxy,
			Log: func(m string) { t.Logf("[vm %3ds] %s", int(time.Since(t0).Seconds()), m) },
		})
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		defer sess.Close()
		for i := 0; i < 60 && arp == ""; i++ {
			e, _ := sess.Extract()
			if e != nil && e.Token != "" {
				if b, derr := base64.StdEncoding.DecodeString(e.Token); derr == nil {
					var o map[string]any
					if json.Unmarshal(b, &o) == nil && o["ark"] != "" && o["bfp"] != nil {
						arp = e.Token
					}
				}
			}
			time.Sleep(3 * time.Second)
		}
	}
	t.Logf("arp len=%d", len(arp))

	payloads := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil)
	for att := 0; att < 3; att++ {
		body, _ := json.Marshal(payloads[0])
		data, mime, gerr := c.GenerateImage(ctx, token, arp, string(raw), "gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil, false)
		_ = body
		if gerr == nil {
			t.Logf("attempt %d OK bytes=%d mime=%s", att, len(data), mime)
			_ = os.WriteFile(`F:\_gen_exp.png`, data, 0o644)
			return
		}
		t.Logf("attempt %d: %v", att, gerr)
		time.Sleep(6 * time.Second)
	}
	t.Fatal("all attempts failed")
}
