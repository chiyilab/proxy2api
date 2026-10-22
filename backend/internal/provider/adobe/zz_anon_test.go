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

// TestLiveAnon:无账号匿名链路 —— 社区帖称登出可生成 partner 模型。
// 空种子 VM 铸 arp → 会话 cookie 换匿名 token → 提交。
func TestLiveAnon(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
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
	t.Logf("arp ready %s len=%d", time.Since(t0).Round(time.Second), len(arp))
	// 会话 cookie 换匿名 token
	t.Logf("session cookies: %d chars", len(cookies))
	// 匿名交换直接裸调 doCookieExchange —— Express token 即可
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
	t.Logf("anon token: %d chars uid=%v", len(token), ExtractAccountID(token) != "")
	if token == "" {
		t.Fatalf("no token: %s", clip([]byte(fmt.Sprint(payload)), 300))
	}
	for att := 0; att < 3; att++ {
		payloads := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil)
		body, _ := json.Marshal(payloads[0])
		code, resp, serr := sess.SubmitSameClient(ctx, token, arp, cookies, buildSubmitNonce(token, "a red apple"), body)
		t.Logf("anon attempt %d: %d %s err=%v", att, code, clip([]byte(resp), 200), serr)
		if code == 200 {
			return
		}
		time.Sleep(8 * time.Second)
	}
}
