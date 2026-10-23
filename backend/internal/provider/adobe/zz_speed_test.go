package adobe

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// 测 ARP 复用：第一次铸造耗时，第二次应命中热缓存（≈0s）。
func TestARPSpeed(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	cf := os.Getenv("ADOBE_TEST_COOKIE_FILE")
	raw, err := os.ReadFile(cf)
	if err != nil {
		t.Skip("no cookie file")
	}
	p := NewPool("")
	// 去掉 cookie 里的 vendor 会话，强制走 VM 铸造（否则会走 cookie 直取，0s）。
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
	rt := AccountRuntime{ID: 1, Cookie: strings.Join(kept, "; "), Proxy: os.Getenv("ADOBE_TEST_PROXY"), WorkDir: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	t0 := time.Now()
	r1, src1, err := p.arpValue(ctx, rt)
	if err != nil {
		t.Fatalf("mint1: %v", err)
	}
	t.Logf("mint #1: %v src=%s len=%d", time.Since(t0).Round(100*time.Millisecond), src1, len(r1.Token))

	t0 = time.Now()
	r2, src2, err := p.arpValue(ctx, rt)
	if err != nil {
		t.Fatalf("mint2: %v", err)
	}
	t.Logf("mint #2: %v src=%s len=%d same=%v", time.Since(t0).Round(time.Millisecond), src2, len(r2.Token), r1.Token == r2.Token)
}
