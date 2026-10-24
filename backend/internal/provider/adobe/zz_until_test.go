package adobe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// 反复重铸，直到自然评级出现 a4（或提交成功）。
func TestUntilA4(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	c := NewClient("", proxy)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	res, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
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
	cookie := strings.Join(kept, "; ")
	ua := strings.TrimSpace(os.Getenv("ADOBE_TEST_UA"))
	if ua == "" {
		ua = sherlockUA
	}

	for round := 0; round < 6; round++ {
		p := NewPool("")
		rt := AccountRuntime{ID: int64(round + 1), Cookie: cookie, Proxy: proxy, WorkDir: t.TempDir()}
		t0 := time.Now()
		sres, src, err := p.arpValue(ctx, rt)
		if err != nil {
			t.Logf("round %d mint err %v", round, err)
			continue
		}
		grade := ""
		if b, e := base64.StdEncoding.DecodeString(sres.Token); e == nil {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				if ftr, _ := m["ftr"].(string); ftr != "" {
					ps := strings.Split(ftr, "_")
					if len(ps) > 3 {
						grade = ps[3]
					}
				}
			}
		}
		t.Logf("round %d mint %v src=%s grade=%s", round, time.Since(t0).Round(time.Second), src, grade)
		if strings.Contains(grade, "a4") {
			data, meta, gerr := c.GenerateImage(ctx, res.AccessToken, sres.Token, "", "gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil, true)
			t.Logf("round %d submit err=%v bytes=%d meta=%v", round, gerr, len(data), meta)
			if gerr == nil {
				_ = os.WriteFile(`F:\vivid2api\_a4_ok.png`, data, 0o644)
				return
			}
		}
	}
	t.Log("no a4 in 6 rounds")
}
