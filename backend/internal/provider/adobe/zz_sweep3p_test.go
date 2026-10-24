package adobe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
)

// TestLiveSweep3p:408 是 partner 通道应答 —— 匿名会话挨个刷 modelId@version,
// 找出非 408 的上游组合。ADR_SWEEP 可自定义逗号列表覆盖默认。
func TestLiveSweep3p(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	src, err := NewPool("").sherlockSource()
	if err != nil {
		t.Fatalf("src: %v", err)
	}
	t0 := time.Now()
	_, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
		SherlockJS: src, SeedCookies: "", PageURL: "https://firefly.adobe.com/",
		ClientID: clioClientID, UserAgent: sherlockUA, Proxy: proxy,
		Log: func(m string) { t.Logf("[vm %3ds] %s", int(time.Since(t0).Seconds()), m) },
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sess.Close()
	var arp, cookies string
	for i := 0; i < 60; i++ {
		e, _ := sess.Extract()
		if e != nil && e.Token != "" {
			if b, derr := base64.StdEncoding.DecodeString(e.Token); derr == nil {
				var o map[string]any
				if json.Unmarshal(b, &o) == nil {
					if a, _ := o["ark"].(string); a != "" && o["bfp"] != nil && strings.Contains(fmt.Sprint(o["ftr"]), "-v2") {
						arp, cookies = e.Token, e.Cookies
						break
					}
				}
			}
		}
		time.Sleep(3 * time.Second)
	}
	if arp == "" {
		t.Fatal("no arp")
	}
	t.Logf("arp ready %s len=%d", time.Since(t0).Round(time.Second), len(arp))
	sess2, err := NewClient("", proxy).newTLSClient()
	if err != nil {
		t.Fatal(err)
	}
	body := "client_id=" + clientID + "&guest_allowed=true&scope=" + strings.ReplaceAll(scopeValue, ",", "%2C")
	payload, err := doCookieExchange(ctx, sess2, cookies, body, "https://new.express.adobe.com")
	if err != nil {
		t.Fatalf("anon exchange: %v", err)
	}
	token := strings.TrimSpace(stringValue(payload["access_token"]))
	if token == "" {
		t.Fatalf("no token: %s", clip([]byte(fmt.Sprint(payload)), 300))
	}
	t.Logf("anon token: %d chars", len(token))

	variants := []string{
		"gpt-image-2.5-flare", // 控制组 —— 应 408
		"gpt-image@2",
		"gpt-image@1.5",
		"gpt-image@2.5",
		"gpt-image@gpt-image-2.5",
		"gpt-image@gpt-image-2.5-std",
		"gpt-image@1",
		"flux@fluxPro",
		"flux@flux1.1-pro",
		"flux@FLUX1.1-pro",
		"flux@flux-kontext-pro",
		"flux@flux-schnell",
		"flux@pro",
		"ideogram@ideogram-3",
		"ideogram@3",
		"imagen@imagen-4",
		"imagen@4",
		"gemini@nano-banana",
		"runway@gen4",
	}
	if v := os.Getenv("ADR_SWEEP"); v != "" {
		variants = strings.Split(v, ",")
	}
	for _, mv := range variants {
		payloads := BuildImagePayloadCandidates(strings.TrimSpace(mv), "a red apple", "1:1", "1K", nil)
		body, _ := json.Marshal(payloads[0])
		code, resp, serr := sess.SubmitSameClient(ctx, token, arp, cookies, buildSubmitNonce(token, "a red apple"), body)
		t.Logf("sweep %-28s → %d %s err=%v", mv, code, clip([]byte(resp), 160), serr)
		if code == 200 || code == 202 {
			t.Logf(">>> HIT %s — 非 408 通道", mv)
			return
		}
		time.Sleep(4 * time.Second)
	}
}
