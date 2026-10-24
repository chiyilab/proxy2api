package adobe

import (
	"context"
	"fmt"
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
	// POST 一个 modelVersion=2(gpt-image-2,昨天 07:16 也出过 200 的形态)
	body := `{"n":1,"seeds":[1],"output":{"storeInputs":true},"prompt":"a red apple","size":{"width":1024,"height":1024},"referenceBlobs":[],"caiClaimVersion":2,"modelSpecificPayload":{"size":"auto"},"modelId":"gpt-image","modelVersion":"2","generationMetadata":{"module":"text2image","submodule":"ff-image-generate"},"generationSettings":{"detailLevel":3}}`
	req, _ := http.NewRequest(http.MethodPost, submitURL, strings.NewReader(body))
	req = req.WithContext(ctx)
	req.Header.Set("authorization", "Bearer "+strings.TrimSpace(ex.AccessToken))
	req.Header.Set("x-api-key", "clio-playground-web")
	req.Header.Set("content-type", "application/json")
	req.Header.Set("origin", "https://firefly.adobe.com")
	req.Header.Set("referer", "https://firefly.adobe.com/")
	req.Header.Set("user-agent", sess.fp.userAgent)
	resp, err := sess.client.Do(req)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	fmt.Println("POST gpt-image-2:", resp.StatusCode, clip(b, 400))
}
