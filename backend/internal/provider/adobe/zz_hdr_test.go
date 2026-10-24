package adobe

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
)

// 打印 408 响应的全部响应头，找 x-access-* 线索。
func Test408Headers(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	res, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	p := NewPool("")
	rt := AccountRuntime{ID: 1, Cookie: string(raw), Proxy: os.Getenv("ADOBE_TEST_PROXY"), WorkDir: t.TempDir()}
	sres, src, err := p.arpValue(ctx, rt)
	if err != nil {
		t.Fatalf("arp: %v", err)
	}
	t.Logf("arp src=%s len=%d", src, len(sres.Token))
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
		"x-arp-session-id":   {sres.Token},
		"x-nonce":            {buildSubmitNonce(res.AccessToken, "a red apple")},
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
	t.Logf("STATUS %d", r.StatusCode)
	for k, v := range r.Header {
		t.Logf("H %s: %s", k, v)
	}
	t.Logf("BODY %s", clip(b, 400))
}
