package adobe

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
)

// 用铸 ARP 的同一条 TLS 连接提交（浏览器行为），验证“ARP 绑定连接”假设。
func TestSameConn(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	c := NewClient("", proxy)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	res, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	src, err := NewPool("").sherlockSource()
	if err != nil {
		t.Fatal(err)
	}
	_, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
		SherlockJS: src, SeedCookies: string(raw), PageURL: "https://firefly.adobe.com/",
		ClientID: clioClientID, UserAgent: sherlockUA, Proxy: proxy,
		Log: func(m string) { t.Logf("[vm] %s", m[:min(len(m), 120)]) },
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sess.Close()
	var sres *waa.SherlockResult
	for i := 0; i < 60; i++ {
		e, xerr := sess.Extract()
		if xerr != nil {
			t.Logf("extract err %v", xerr)
			break
		}
		if e != nil && e.Token != "" && e.Arkose != "" && e.BFP != "" && arpHasPow(e.Token) {
			sres = e
			break
		}
		time.Sleep(2 * time.Second)
	}
	if sres == nil {
		t.Fatal("no arp")
	}
	payload := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil)[0]
	body, _ := json.Marshal(payload)
	nonce := buildSubmitNonce(res.AccessToken, "a red apple")
	st, txt, err := sess.SubmitSameClient(ctx, res.AccessToken, sres.Token, string(raw), nonce, body)
	t.Logf("SAME-CONN status=%d err=%v body=%s", st, err, clip([]byte(txt), 300))
}
