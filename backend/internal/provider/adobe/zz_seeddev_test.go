package adobe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
)

// 用他们真机的 forterToken 做种子，看 VM 铸出来的评级能不能变成 m4。
func TestSeedRealDevice(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	ftr := strings.TrimSpace(os.Getenv("SEED_FTR"))
	if ftr == "" {
		t.Skip("no SEED_FTR")
	}
	seed := "forterToken=" + strings.TrimSuffix(ftr, "_tt") + "; forter=" + ftr
	src, err := NewPool("").sherlockSource()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	t0 := time.Now()
	_, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
		SherlockJS: src, SeedCookies: seed, PageURL: "https://firefly.adobe.com/",
		ClientID: clioClientID, UserAgent: sherlockUA, Proxy: os.Getenv("ADOBE_TEST_PROXY"),
		Log: func(m string) {
			if strings.Contains(m, "mmdiag") {
				t.Logf("[vm %3ds] %s", int(time.Since(t0).Seconds()), m)
			}
		},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sess.Close()
	var sres *waa.SherlockResult
	for i := 0; i < 80; i++ {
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
	var f map[string]any
	if b, e := base64.StdEncoding.DecodeString(sres.Token); e == nil {
		_ = json.Unmarshal(b, &f)
	}
	t.Logf("SEEDED ARP ftr=%v", f["ftr"])
	t.Logf("SEEDED ARP ark=%v", strClip(f["ark"], 90))
}

func strClip(v any, n int) string {
	s := ""
	if v != nil {
		s = v.(string)
	}
	if len(s) > n {
		return s[:n]
	}
	return s
}