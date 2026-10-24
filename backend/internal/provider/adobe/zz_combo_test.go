package adobe

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
)

// 用新 exchange 出的 token + 外部给的真 ARP/nonce 组合提交。
func TestCombo(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	ck, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	arpB, err := os.ReadFile(`F:\vivid2api\_combo_arp.txt`)
	if err != nil {
		t.Skip("no arp")
	}
	arp := strings.TrimSpace(string(arpB))
	nonce := strings.TrimSpace(os.Getenv("COMBO_NONCE"))
	if nonce == "" {
		t.Skip("no nonce")
	}
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	res, err := c.ExchangeCookie(ctx, strings.TrimSpace(string(ck)))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	t.Logf("token uid=%v", decodeJWTPayload(res.AccessToken)["user_id"])
	sess, err := c.newTLSClient()
	if err != nil {
		t.Fatal(err)
	}
	payload := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil)[0]
	body, _ := json.Marshal(payload)
	req, _ := fhttp.NewRequest(fhttp.MethodPost, submitURL, bytes.NewReader(body))
	req.Header = fhttp.Header{
		"authorization":      {"Bearer " + res.AccessToken},
		"x-api-key":          {"clio-playground-web"},
		"x-arp-session-id":   {arp},
		"x-nonce":            {nonce},
		"content-type":       {"application/json"},
		"accept":             {"*/*"},
		"accept-language":    {"en-US,en;q=0.9"},
		"origin":             {"https://firefly.adobe.com"},
		"priority":           {"u=1, i"},
		"referer":            {"https://firefly.adobe.com/"},
		"sec-fetch-dest":     {"empty"},
		"sec-fetch-mode":     {"cors"},
		"sec-fetch-site":     {"cross-site"},
		"user-agent":         {sess.fp.userAgent},
		fhttp.HeaderOrderKey: {"accept", "accept-language", "authorization", "content-type", "origin", "priority", "referer", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "user-agent", "x-api-key", "x-arp-session-id", "x-nonce"},
	}
	if sess.fp.secCHUA != "" {
		req.Header.Set("sec-ch-ua", sess.fp.secCHUA)
		req.Header.Set("sec-ch-ua-mobile", "?0")
		req.Header.Set("sec-ch-ua-platform", sess.fp.platform)
	}
	r, err := sess.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	t.Logf("STATUS %d %s", r.StatusCode, clip(b, 300))
}
