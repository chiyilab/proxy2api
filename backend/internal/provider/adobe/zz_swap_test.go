package adobe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
)

// TestLiveSwapFtr:VM 铸 ARP 后把 ftr 段换成 ADOBE_TEST_FTR(浏览器 a4 token),
// 验证 408 是不是 forter token 评级所致。
func TestLiveSwapFtr(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	swap := os.Getenv("ADOBE_TEST_FTR")
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	c := NewClient("", proxy)
	ex, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	token := strings.TrimSpace(ex.AccessToken)
	t.Logf("token ok uid=%v", ExtractAccountID(token) != "")

	src, err := NewPool("").sherlockSource()
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	seed := string(raw)
	dev := os.Getenv("ADOBE_TEST_DEV")
	if swap != "" {
		// 把浏览器 a4 forterToken 连设备一起种进去:jar 里 forterToken +
		// DeviceID/PowDevice 都指向它的 32hex 前缀 —— 服务端按老设备评级
		seed += "; forterToken=" + swap
		if dev == "" && len(swap) >= 32 {
			dev = swap[:32]
		}
	}
	ua := sherlockUA
	if v := os.Getenv("ADOBE_TEST_UA"); v != "" {
		ua = v
	}
	_, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
		SherlockJS: src, SeedCookies: seed, PageURL: "https://firefly.adobe.com/",
		ClientID: clioClientID, UserAgent: ua, Proxy: proxy,
		DeviceID: dev, PowDevice: dev,
		Log: func(m string) { t.Logf("[vm %3ds] %s", int(time.Since(t0).Seconds()), m) },
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sess.Close()
	var arp, cookies string
	// ADOBE_TEST_ARP_FROM: 从外部 warm cookie 文件直接取 sherlockToken 与
	// 会话 cookie(浏览器 m4 铸),跳过 VM 铸——验证 a4 arp 提交通道。
	if warm := os.Getenv("ADOBE_TEST_ARP_FROM"); warm != "" {
		wb, _ := os.ReadFile(warm)
		arp = ARPFromCookie(string(wb))
		cookies = string(wb)
		if arp == "" {
			t.Fatal("warm file has no sherlockToken")
		}
	} else {
		for i := 0; i < 60; i++ {
			e, _ := sess.Extract()
			if e != nil && e.Token != "" {
				if b, derr := base64.StdEncoding.DecodeString(e.Token); derr == nil {
					var o map[string]any
					if json.Unmarshal(b, &o) == nil && o["ark"] != "" && o["bfp"] != nil {
						arp, cookies = e.Token, e.Cookies
						break
					}
				}
			}
			time.Sleep(3 * time.Second)
		}
	}
	if arp == "" {
		t.Fatal("no arp")
	}
	_ = os.WriteFile(`F:\_vm_arp.txt`, []byte(arp), 0o644)
	_ = os.WriteFile(`F:\_vm_arp_cookies.txt`, []byte(cookies), 0o644)
	t.Logf("arp minted %s", time.Since(t0).Round(time.Second))
	if swap != "" {
		b, _ := base64.StdEncoding.DecodeString(arp)
		var o map[string]any
		_ = json.Unmarshal(b, &o)
		t.Logf("orig ftr=%.50s", fmt.Sprint(o["ftr"]))
		o["ftr"] = swap
		nb, _ := json.Marshal(o)
		arp = base64.StdEncoding.EncodeToString(nb)
		t.Logf("swapped ftr=%.50s", swap)
	}
	payloads := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil)
	for att := 0; att < 2; att++ {
		body, _ := json.Marshal(payloads[0])
		code, resp, serr := sess.SubmitSameClient(ctx, token, arp, cookies, buildSubmitNonce(token, "a red apple"), body)
		t.Logf("attempt %d: %d %s err=%v", att, code, clip([]byte(resp), 220), serr)
		if code == 200 {
			return
		}
		time.Sleep(6 * time.Second)
	}
	t.Fatal("all attempts failed")
}
