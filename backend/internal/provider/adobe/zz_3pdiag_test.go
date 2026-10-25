package adobe

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	http "github.com/bogdanfinn/fhttp"
)

// TestLive3pEndpoints:探查 firefly-3p 还活着的端点与权限返回——
// 区分"通道宕"和"账号权限被撤"。
func TestLive3pEndpoints(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	ex, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	sess, err := c.newTLSClient()
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{
		"https://firefly-3p.ff.adobe.io/v2/3p-images/models",
		"https://firefly-3p.ff.adobe.io/v2/3p-images/generate-async",
		"https://firefly-3p.ff.adobe.io/v1/models",
		"https://firefly-3p.ff.adobe.io/v2/models",
		"https://firefly-3p.ff.adobe.io/v2/3p-images",
	} {
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		req = req.WithContext(ctx)
		req.Header.Set("authorization", "Bearer "+strings.TrimSpace(ex.AccessToken))
		req.Header.Set("x-api-key", "clio-playground-web")
		req.Header.Set("user-agent", sess.fp.userAgent)
		resp, err := sess.client.Do(req)
		if err != nil {
			t.Logf("%s -> ERR %v", u, err)
			continue
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Logf("%s -> %d %s", u, resp.StatusCode, clip(b, 400))
	}
	// 四档对照:arp × nonce 组合。x-nonce 是我们猜的 sha256(userID-prompt)——
	// 可能真实请求根本不带这个头,或伪造 nonce 被判篡改。
	body := `{"n":1,"seeds":[1],"output":{"storeInputs":true},"prompt":"a red apple","size":{"width":1024,"height":1024},"referenceBlobs":[],"caiClaimVersion":2,"modelSpecificPayload":{"size":"auto"},"modelId":"gpt-image","modelVersion":"2","generationMetadata":{"module":"text2image","submodule":"ff-image-generate"},"generationSettings":{"detailLevel":3}}`
	arp := ""
	if f := os.Getenv("ADOBE_TEST_ARP_FROM"); f != "" {
		if wb, _ := os.ReadFile(f); len(wb) > 0 {
			arp = ARPFromCookie(string(wb))
		}
	}
	for _, tc := range []struct {
		name  string
		arp   string
		nonce string
	}{
		{"a4-arp+nononce", arp, ""},
		{"a4-arp+fakenonce", arp, buildSubmitNonce(ex.AccessToken, "a red apple")},
		{"noarp+nononce", "", ""},
	} {
		req, _ := http.NewRequest(http.MethodPost, submitURL, strings.NewReader(body))
		req = req.WithContext(ctx)
		req.Header.Set("authorization", "Bearer "+strings.TrimSpace(ex.AccessToken))
		req.Header.Set("x-api-key", "clio-playground-web")
		req.Header.Set("content-type", "application/json")
		req.Header.Set("origin", "https://firefly.adobe.com")
		req.Header.Set("referer", "https://firefly.adobe.com/")
		req.Header.Set("user-agent", sess.fp.userAgent)
		if tc.arp != "" {
			req.Header.Set("x-arp-session-id", tc.arp)
		}
		if tc.nonce != "" {
			req.Header.Set("x-nonce", tc.nonce)
		}
		resp, err := sess.client.Do(req)
		if err != nil {
			t.Logf("%s -> ERR %v", tc.name, err)
			continue
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Logf("%s -> %d %s", tc.name, resp.StatusCode, clip(b, 300))
		time.Sleep(3 * time.Second)
	}
}
