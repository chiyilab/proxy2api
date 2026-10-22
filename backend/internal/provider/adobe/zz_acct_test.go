package adobe

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveAcctGen:拿另一个真实账号(cookie 文件)走完整池子 Generate。
// ADOBE_TEST_COOKIE_FILE 指 cookie 文件;ADOBE_TEST_MODEL 默认 gpt-image-2.5-flare。
func TestLiveAcctGen(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	f := os.Getenv("ADOBE_TEST_COOKIE_FILE")
	raw, err := os.ReadFile(f)
	if err != nil {
		t.Skip("no cookie file: " + f)
	}
	model := os.Getenv("ADOBE_TEST_MODEL")
	if model == "" {
		model = "gpt-image-2.5-flare"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	pool := NewPool("")
	rt := AccountRuntime{ID: 1, Cookie: string(raw), Proxy: os.Getenv("ADOBE_TEST_PROXY"), WorkDir: t.TempDir()}
	data, mime, err := pool.Generate(ctx, rt, model, "a red apple on a wooden table", "1:1", "1K", nil)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	t.Logf("OK bytes=%d mime=%s", len(data), mime)
	_ = os.WriteFile(`F:\_gen_acct.png`, data, 0o644)
}
