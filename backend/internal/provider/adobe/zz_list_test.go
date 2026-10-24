package adobe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 枚举本地 cookie 文件：换 token → 查邮箱/额度，找出还能用的号。
func TestListAccounts(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	var files []string
	for _, pat := range []string{`F:\adobe-pro\out\*.txt`, `F:\image2api\_tmp_cookie*.txt`} {
		m, _ := filepath.Glob(pat)
		files = append(files, m...)
	}
	c := NewClient("", "")
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil || len(raw) < 50 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		res, err := c.ExchangeCookie(ctx, string(raw))
		if err != nil {
			t.Logf("%-40s ERR %v", filepath.Base(f), clip([]byte(err.Error()), 90))
			cancel()
			continue
		}
		prof, _ := c.FetchAccountProfile(ctx, res.AccessToken)
		email := stringValue(prof["email"])
		cred, _ := c.FetchCreditsBalance(ctx, res.AccessToken)
		t.Logf("%-40s email=%-32s remaining=%v total=%v", filepath.Base(f), email, cred["remaining"], cred["total"])
		cancel()
	}
	_ = strings.TrimSpace("")
}
