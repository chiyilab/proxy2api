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

// 设备历史：把上次铸出的 forterToken 存盘，下次作为种子喂回，看设备号是否
// 复用、pow 是否刷新、3p 是否 200。
func TestDeviceHistory(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	tokB, err := os.ReadFile(`F:\_tok.txt`)
	if err != nil {
		t.Skip("no tok")
	}
	token := strings.TrimSpace(string(tokB))
	const store = `F:\vivid2api\_forter_hist.txt`

	var seed string
	if b, e := os.ReadFile(store); e == nil {
		ftr := strings.TrimSpace(string(b))
		if ftr != "" {
			seed = "forterToken=" + strings.TrimSuffix(ftr, "_tt") + "; forter=" + ftr
			t.Logf("seed device from history: %s", ftr[:32])
		}
	}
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
			if strings.Contains(m, "mmdiag") || strings.Contains(m, "pow next") {
				t.Logf("[vm %3ds] %s", int(time.Since(t0).Seconds()), m)
			}
		},
	})
	if err != nil {
		t.Fatalf("SherlockStart: %v", err)
	}
	defer sess.Close()

	var sres *waa.SherlockResult
	for i := 0; i < 100; i++ {
		e, xerr := sess.Extract()
		if xerr != nil {
			t.Logf("extract err=%v", xerr)
			break
		}
		if e != nil && e.Token != "" && e.Arkose != "" && e.BFP != "" && arpHasPow(e.Token) {
			sres = e
			break
		}
		time.Sleep(3 * time.Second)
	}
	if sres == nil {
		t.Fatal("no arp")
	}
	var f map[string]any
	if b, e := base64.StdEncoding.DecodeString(sres.Token); e == nil {
		_ = json.Unmarshal(b, &f)
	}
	ftr, _ := f["ftr"].(string)
	t.Logf("arp ftr=%s", ftr)
	// 存历史（设备 + pow）
	if ftr != "" {
		_ = os.WriteFile(store, []byte(ftr), 0o644)
	}
	// 提交 3p 看结果
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	for i := 0; i < 2; i++ {
		data, meta, gerr := c.GenerateImage(ctx, token, sres.Token, "", "gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil, true)
		t.Logf("submit %d: err=%v bytes=%d meta=%v", i, gerr, len(data), meta)
		if gerr == nil {
			_ = os.WriteFile(`F:\vivid2api\_device_ok.png`, data, 0o644)
			return
		}
		time.Sleep(5 * time.Second)
	}
}
