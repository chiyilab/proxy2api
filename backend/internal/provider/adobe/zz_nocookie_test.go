package adobe

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// 对比浏览器：3p 提交不带 Cookie 头。验证 Cookie 是否是 408 来源。
func TestNoCookie(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	c := NewClient("", proxy)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	res, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	p := NewPool("")
	// 去掉 cookie 里的旧 vendor 会话，强制 VM 新铸 ARP（否则会直接用 13h 前的旧 token）
	strip := map[string]bool{"sherlockToken": true, "forterToken": true, "forter": true, "arkose": true, "bfp": true}
	var kept []string
	for _, kv := range strings.Split(string(raw), ";") {
		kv = strings.TrimSpace(kv)
		if kv == "" {
			continue
		}
		name := kv
		if i := strings.IndexByte(kv, '='); i > 0 {
			name = kv[:i]
		}
		if !strip[name] {
			kept = append(kept, kv)
		}
	}
	rt := AccountRuntime{ID: 1, Cookie: strings.Join(kept, "; "), Proxy: proxy, WorkDir: t.TempDir()}
	sres, src, err := p.arpValue(ctx, rt)
	if err != nil {
		t.Fatalf("arp: %v", err)
	}
	t.Logf("arp src=%s len=%d", src, len(sres.Token))
	for i := 0; i < 2; i++ {
		data, meta, gerr := c.GenerateImage(ctx, res.AccessToken, sres.Token, "", "gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil, true)
		t.Logf("no-cookie #%d err=%v bytes=%d meta=%v", i, gerr, len(data), meta)
		if gerr == nil {
			_ = os.WriteFile(`F:\vivid2api\_nocookie_ok.png`, data, 0o644)
			return
		}
		time.Sleep(3 * time.Second)
	}
}
