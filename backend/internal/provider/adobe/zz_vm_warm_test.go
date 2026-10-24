package adobe

// 临时:E2E 验证「暖机 cookie(含真实 forter/arkose)+ VM 重铸 ARP + 本号 token 提交」。
// 用法:
//   $env:ADOBE_TEST_LIVE=1; $env:ADOBE_TEST_COOKIE_FILE='F:\adobe-pro\out\fresh1.warm.txt'
//   go test ./internal/provider/adobe -run TestVMWarmE2E -v -count=1 -timeout 15m
// 不提交此文件。

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"

	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
)

// seedForterDevice 取种子 cookie 里 forterToken 的设备号（32hex 前缀）。
func seedForterDevice(raw string) string {
	for _, name := range []string{"forterToken", "forter"} {
		for _, p := range strings.Split(raw, ";") {
			p = strings.TrimSpace(p)
			if strings.HasPrefix(p, name+"=") {
				v := strings.TrimPrefix(p, name+"=")
				v = strings.SplitN(v, "_", 2)[0]
				v = strings.TrimSpace(v)
				if len(v) == 32 {
					return v
				}
			}
		}
	}
	return ""
}

// swapFTRDevice 把 ARP 里 ftr 的设备号换成真实浏览器设备号，时间戳刷新为
// 现在，评级归一到浏览器满信号时的 UDF43-mnf-a4；pow 段保持 VM 新解的。
func swapFTRDevice(token, dev string) (out, before, after string) {
	raw, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		return "", "", ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", "", ""
	}
	ftr, _ := m["ftr"].(string)
	parts := strings.Split(ftr, "_")
	if len(parts) < 6 {
		return "", "", ""
	}
	before = ftr
	parts[0] = dev
	parts[1] = fmt.Sprintf("%d", time.Now().UnixMilli())
	if len(parts) > 3 {
		parts[3] = "UDF43-mnf-a4"
	}
	ftr = strings.Join(parts, "_")
	after = ftr
	m["ftr"] = ftr
	b, err := json.Marshal(m)
	if err != nil {
		return "", before, after
	}
	return base64.StdEncoding.EncodeToString(b), before, after
}

func stripCookie(raw string, names ...string) string {
	drop := map[string]bool{}
	for _, n := range names {
		drop[n] = true
	}
	var keep []string
	for _, p := range strings.Split(raw, ";") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		k := p
		if i := strings.IndexByte(p, '='); i > 0 {
			k = strings.TrimSpace(p[:i])
		}
		if drop[k] {
			continue
		}
		keep = append(keep, p)
	}
	return strings.Join(keep, "; ")
}

func TestLiveCookieARP(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	tokB, err := os.ReadFile(`F:\_tok.txt`)
	if err != nil {
		t.Skip("no tok")
	}
	arpB, err := os.ReadFile(`F:\vivid2api\_live_arp.txt`)
	if err != nil {
		t.Skip("no arp")
	}
	ckB, err := os.ReadFile(`F:\vivid2api\_live_cookie.txt`)
	if err != nil {
		t.Skip("no cookie")
	}
	arp := strings.TrimSpace(string(arpB))
	raw := strings.TrimSpace(string(ckB))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	t.Logf("token uid=%s arpLen=%d cookieLen=%d", ExtractAccountID(strings.TrimSpace(string(tokB))), len(arp), len(raw))
	if b, derr := base64.StdEncoding.DecodeString(arp); derr == nil {
		var o map[string]any
		if json.Unmarshal(b, &o) == nil {
			t.Logf("arp sid=%v ftr=%v", o["sid"], o["ftr"])
		}
	}
	ck := submitCookie(raw, "")
	tok := strings.TrimSpace(string(tokB))
	// 先确认 cookie 与 token 是不是同一个号：cookie 换出来的 token uid 才是
	// 与这条 ARP 同源的会话。
	if res, xerr := c.ExchangeCookie(ctx, raw); xerr == nil {
		t.Logf("cookie exchange uid=%s", ExtractAccountID(res.AccessToken))
		tok = res.AccessToken
	} else {
		t.Logf("cookie exchange failed: %v", xerr)
	}
	for att := 0; att < 3; att++ {
		data, meta, gerr := c.GenerateImage(ctx, tok, arp, ck, "gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil, true)
		t.Logf("cookie-arp %d: err=%v bytes=%d meta=%v", att, gerr, len(data), meta)
		if gerr == nil {
			_ = os.WriteFile(`F:\vivid2api\_cookie_arp_ok.png`, data, 0o644)
			return
		}
		time.Sleep(8 * time.Second)
	}
}

func TestReplayBrowserARP(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	rawB, err := os.ReadFile(`F:\vivid2api\_ui_submit.json`)
	if err != nil {
		t.Skip("no _ui_submit.json")
	}
	var dump struct {
		Headers map[string]string `json:"headers"`
		Cookie  string            `json:"cookie"`
	}
	if err := json.Unmarshal(rawB, &dump); err != nil {
		t.Fatal(err)
	}
	arp := strings.TrimSpace(dump.Headers["x-arp-session-id"])
	if arp == "" {
		t.Fatal("dump has empty arp")
	}
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	c := NewClient("", proxy)
	res, err := c.ExchangeCookie(ctx, dump.Cookie)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	t.Logf("token client_id=%v arpLen=%d cookieLen=%d", decodeJWTPayload(res.AccessToken)["client_id"], len(arp), len(dump.Cookie))
	ck := submitCookie(dump.Cookie, "")
	for att := 0; att < 6; att++ {
		data, meta, gerr := c.GenerateImage(ctx, res.AccessToken, arp, ck, "gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil, true)
		t.Logf("replay %d: err=%v bytes=%d meta=%v", att, gerr, len(data), meta)
		if gerr == nil {
			_ = os.WriteFile(`F:\vivid2api\_replay_ok.png`, data, 0o644)
			return
		}
		time.Sleep(15 * time.Second)
	}
}

func TestExchangeOnly(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	rawB, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	res, xerr := c.ExchangeCookie(ctx, string(rawB))
	if xerr != nil {
		t.Fatalf("exchange err: %v", xerr)
	}
	t.Logf("token uid=%s len=%d", ExtractAccountID(res.AccessToken), len(res.AccessToken))
}

func TestEnumAccounts(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	files, _ := filepath.Glob(`F:\adobe-pro\out\*.warm.txt`)
	files2, _ := filepath.Glob(`F:\adobe-pro\out\*.cookie.txt`)
	files = append(files, files2...)
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		c := NewClient("", proxy)
		res, xerr := c.ExchangeCookie(ctx, string(raw))
		if xerr != nil {
			t.Logf("%-44s exchange err: %v", filepath.Base(f), xerr)
			cancel()
			continue
		}
		prof := ""
		if p, e := c.FetchAccountProfile(ctx, res.AccessToken); e == nil {
			prof = strings.TrimSpace(stringValue(p["email"]))
		}
		plan, rem := "", -1
		if b, e := c.FetchCreditsBalance(ctx, res.AccessToken); e == nil && b != nil {
			plan = strings.TrimSpace(stringValue(b["plan"]))
			if v, ok := b["remaining"].(int); ok {
				rem = v
			}
		}
		t.Logf("%-44s uid=%s email=%s plan=%s remaining=%d", filepath.Base(f), ExtractAccountID(res.AccessToken), prof, plan, rem)
		cancel()
	}
}

func TestReplayHAR(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	rawB, err := os.ReadFile(`F:\vivid2api\_har_req.json`)
	if err != nil {
		t.Skip("no har")
	}
	var dump struct {
		ARP   string `json:"arp"`
		Nonce string `json:"nonce"`
		Body  string `json:"body"`
	}
	if err := json.Unmarshal(rawB, &dump); err != nil {
		t.Fatal(err)
	}
	tokB, err := os.ReadFile(`F:\_tok.txt`)
	if err != nil {
		t.Skip("no tok")
	}
	token := strings.TrimSpace(string(tokB))
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	sess, err := c.newTLSClient()
	if err != nil {
		t.Fatal(err)
	}
	req, _ := fhttp.NewRequest(fhttp.MethodPost, submitURL, bytes.NewReader([]byte(dump.Body)))
	req.Header = fhttp.Header{
		"authorization":      {"Bearer " + token},
		"x-api-key":          {"clio-playground-web"},
		"x-arp-session-id":   {dump.ARP},
		"x-nonce":            {dump.Nonce},
		"content-type":       {"application/json"},
		"accept":             {"*/*"},
		"accept-language":    {"zh-CN,zh;q=0.9,en;q=0.8,en-GB;q=0.7,en-US;q=0.6"},
		"origin":             {"https://firefly.adobe.com"},
		"priority":           {"u=1, i"},
		"referer":            {"https://firefly.adobe.com/"},
		"sec-fetch-dest":     {"empty"},
		"sec-fetch-mode":     {"cors"},
		"sec-fetch-site":     {"cross-site"},
		"user-agent":         {sess.fp.userAgent},
		fhttp.HeaderOrderKey: {"accept", "accept-language", "authorization", "content-type", "origin", "priority", "referer", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "user-agent", "x-api-key", "x-arp-session-id", "x-nonce"},
	}
	if sess.fp.secCHUA != "" {
		req.Header.Set("sec-ch-ua", sess.fp.secCHUA)
		req.Header.Set("sec-ch-ua-mobile", "?0")
		req.Header.Set("sec-ch-ua-platform", sess.fp.platform)
	}
	t.Logf("replay har: uid=%s arpLen=%d nonce=%s ua=%s", ExtractAccountID(token), len(dump.ARP), dump.Nonce[:12], sess.fp.userAgent)
	for i := 0; i < 3; i++ {
		resp, derr := sess.client.Do(req)
		if derr != nil {
			t.Fatalf("do: %v", derr)
		}
		bd, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Logf("attempt %d: %d %.240s", i, resp.StatusCode, bd)
		if resp.StatusCode == 200 {
			return
		}
		time.Sleep(10 * time.Second)
	}
}

func TestHARFreshPrompt(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	rawB, err := os.ReadFile(`F:\vivid2api\_har_req.json`)
	if err != nil {
		t.Skip("no har")
	}
	var dump struct {
		ARP string `json:"arp"`
	}
	_ = json.Unmarshal(rawB, &dump)
	tokB, _ := os.ReadFile(`F:\_tok.txt`)
	token := strings.TrimSpace(string(tokB))
	if dump.ARP == "" || token == "" {
		t.Skip("missing")
	}
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	sess, err := c.newTLSClient()
	if err != nil {
		t.Fatal(err)
	}
	for _, prompt := range []string{"a red apple", "a blue cat", "sunset over mountains"} {
		payload := BuildImagePayloadCandidates("gpt-image-2.5-flare", prompt, "1:1", "1K", nil)[0]
		body, _ := json.Marshal(payload)
		req, _ := fhttp.NewRequest(fhttp.MethodPost, submitURL, bytes.NewReader(body))
		req.Header = fhttp.Header{
			"authorization":      {"Bearer " + token},
			"x-api-key":          {"clio-playground-web"},
			"x-arp-session-id":   {dump.ARP},
			"x-nonce":            {buildSubmitNonce(token, prompt)},
			"content-type":       {"application/json"},
			"accept":             {"*/*"},
			"accept-language":    {"zh-CN,zh;q=0.9,en;q=0.8,en-GB;q=0.7,en-US;q=0.6"},
			"origin":             {"https://firefly.adobe.com"},
			"priority":           {"u=1, i"},
			"referer":            {"https://firefly.adobe.com/"},
			"sec-fetch-dest":     {"empty"},
			"sec-fetch-mode":     {"cors"},
			"sec-fetch-site":     {"cross-site"},
			"user-agent":         {sess.fp.userAgent},
			fhttp.HeaderOrderKey: {"accept", "accept-language", "authorization", "content-type", "origin", "priority", "referer", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "user-agent", "x-api-key", "x-arp-session-id", "x-nonce"},
		}
		if sess.fp.secCHUA != "" {
			req.Header.Set("sec-ch-ua", sess.fp.secCHUA)
			req.Header.Set("sec-ch-ua-mobile", "?0")
			req.Header.Set("sec-ch-ua-platform", sess.fp.platform)
		}
		resp, derr := sess.client.Do(req)
		if derr != nil {
			t.Logf("%q err=%v", prompt, derr)
			continue
		}
		bd, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Logf("%q: %d %.200s", prompt, resp.StatusCode, bd)
	}
}

func TestTokenCredits(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	tokB, err := os.ReadFile(`F:\_tok.txt`)
	if err != nil {
		t.Skip("no tok")
	}
	token := strings.TrimSpace(string(tokB))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	if b, e := c.FetchCreditsBalance(ctx, token); e != nil {
		t.Logf("credits err=%v", e)
	} else {
		t.Logf("credits=%v", b)
	}
	if p, e := c.FetchAccountProfile(ctx, token); e == nil {
		t.Logf("email=%v", stringValue(p["email"]))
	}
}

func TestVMWarmE2E(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	cookieFile := os.Getenv("ADOBE_TEST_COOKIE_FILE")
	if cookieFile == "" {
		t.Fatal("set ADOBE_TEST_COOKIE_FILE")
	}
	rawB, err := os.ReadFile(cookieFile)
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.TrimSpace(string(rawB))
	proxy := os.Getenv("ADOBE_TEST_PROXY")

	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Minute)
	defer cancel()

	c := NewClient("", proxy)
	// 换 token 走直连（住宅代理下 Adobe 可能按 IP 返回不同会话），提交仍走代理。
	exClient := c
	if os.Getenv("ADOBE_EXCHANGE_DIRECT") != "" {
		exClient = NewClient("", "")
	}
	res, err := exClient.ExchangeCookie(ctx, raw)
	if err != nil {
		// cookie 过期时用外部给的 access token 继续跑 VM 铸 ARP 这一半。
		if tokB, terr := os.ReadFile(`F:\_tok.txt`); terr == nil && strings.TrimSpace(string(tokB)) != "" {
			t.Logf("exchange failed (%v), fallback to F:\\_tok.txt", err)
			res = &CookieExchangeResult{AccessToken: strings.TrimSpace(string(tokB))}
		} else {
			t.Fatalf("exchange: %v", err)
		}
	}
	t.Logf("token client_id=%v len=%d", decodeJWTPayload(res.AccessToken)["client_id"], len(res.AccessToken))
	if prof, perr := c.FetchAccountProfile(ctx, res.AccessToken); perr == nil {
		t.Logf("profile email=%v name=%v", strings.TrimSpace(stringValue(prof["email"])), strings.TrimSpace(stringValue(prof["display_name"])))
	} else {
		t.Logf("profile err=%v", perr)
	}
	if bal, berr := c.FetchCreditsBalance(ctx, res.AccessToken); berr == nil {
		t.Logf("credits=%v", bal)
	} else {
		t.Logf("credits err=%v", berr)
	}

	seed := stripCookie(raw, "sherlockToken")
	if os.Getenv("SWAP_DEVICE") != "" || os.Getenv("FORCE_FRESH") != "" || os.Getenv("POW_DEVICE") != "" {
		// 强制 VM 重新跑 pow：去掉浏览器旧的 forter/arkose。
		seed = stripCookie(raw, "sherlockToken", "forterToken", "forter", "arkose")
	}
	powDev := ""
	if os.Getenv("POW_DEVICE") != "" {
		powDev = seedForterDevice(raw)
		t.Logf("pin pow device=%s", powDev)
	}
	src, err := NewPool("").sherlockSource()
	if err != nil {
		t.Fatal(err)
	}
	ua := sherlockUA
	if os.Getenv("RANDUA") != "" {
		rv := 139 + rand.Intn(14) // 139..152
		ua = fmt.Sprintf("Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:%d.0) Gecko/20100101 Firefox/%d.0", rv, rv)
		t.Logf("random UA: %s", ua)
	}
	t0 := time.Now()
	_, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
		SherlockJS:  src,
		SeedCookies: seed,
		PageURL:     "https://firefly.adobe.com/",
		ClientID:    clioClientID,
		UserAgent:   ua,
		Proxy:       proxy,
		PowDevice:   powDev,
		DeviceID:    os.Getenv("DEVICE_ID"),
		Log: func(m string) {
			if strings.Contains(m, "mmdiag") || strings.Contains(m, "sherlockToken emitted") || strings.Contains(m, "ftrEmit") || strings.Contains(m, "ls.") {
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
		if e != nil && strings.TrimSpace(e.Token) != "" {
			sres = e
			if b, derr := base64.StdEncoding.DecodeString(e.Token); derr == nil {
				var o map[string]any
				if json.Unmarshal(b, &o) == nil {
					ftr, _ := o["ftr"].(string)
					t.Logf("[vm %3ds] arp ftr=%s", int(time.Since(t0).Seconds()), ftr)
				}
			}
			if e.Arkose != "" && e.BFP != "" && arpHasPow(e.Token) {
				break
			}
		}
		time.Sleep(3 * time.Second)
	}
	if sres == nil {
		t.Fatal("no arp")
	}
	ck := submitCookie(raw, sres.Cookies)
	if os.Getenv("GRADE_ONLY") != "" {
		// 只改 ftr 的评级段为今天真实浏览器同款，其余（设备号/时间戳/pow）保持 VM 产出。
		if b, derr := base64.StdEncoding.DecodeString(sres.Token); derr == nil {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				ftr, _ := m["ftr"].(string)
				p := strings.Split(ftr, "_")
				if len(p) > 3 {
					grade := os.Getenv("GRADE_EXACT")
					if grade == "" {
						grade = "dUAL43-m4"
					}
					t.Logf("grade only: %s -> %s", p[3], grade)
					p[3] = grade
					m["ftr"] = strings.Join(p, "_")
					if nb, e := json.Marshal(m); e == nil {
						sres.Token = base64.StdEncoding.EncodeToString(nb)
						ck = stripCookie(ck, "sherlockToken")
						ck += "; sherlockToken=" + sres.Token
					}
				}
			}
		}
	}
	if os.Getenv("SWAP_DEVICE") != "" || os.Getenv("POW_DEVICE") != "" {
		dev := seedForterDevice(raw)
		if dev == "" {
			t.Fatal("no seed forter device")
		}
		tok, before, after := swapFTRDevice(sres.Token, dev)
		if tok == "" {
			t.Fatal("swap device failed")
		}
		t.Logf("swap device: %s -> %s", before, after)
		sres.Token = tok
		// Cookie 与 ARP 必须同源:同一个设备号 + 同一份新 pow。
		ck = stripCookie(ck, "sherlockToken", "forterToken", "forter")
		ck += "; sherlockToken=" + tok + "; forterToken=" + strings.TrimSuffix(after, "_tt") + "; forter=" + after
	}
	model := defaultString(os.Getenv("ADOBE_TEST_MODEL"), "gpt-image-2.5-flare")
	if os.Getenv("SAMECLIENT") != "" {
		payload := BuildImagePayloadCandidates(model, "a red apple", "1:1", "1K", nil)[0]
		body, _ := json.Marshal(payload)
		nonce := buildSubmitNonce(res.AccessToken, "a red apple")
		st, bd, serr := sess.SubmitSameClient(ctx, res.AccessToken, sres.Token, ck, nonce, body)
		t.Logf("same-client submit: status=%d err=%v body=%.300s", st, serr, bd)
		if st == 200 {
			return
		}
	}
	warmPrompt := os.Getenv("ADOBE_TEST_PROMPT")
	if warmPrompt == "" {
		warmPrompt = "a red apple on a wooden table"
	}
	warmRatio := os.Getenv("ADOBE_TEST_RATIO")
	if warmRatio == "" {
		warmRatio = "1:1"
	}
	warmRes := os.Getenv("ADOBE_TEST_RESOLUTION")
	if warmRes == "" {
		warmRes = "1K"
	}
	for att := 0; att < 3; att++ {
		data, meta, gerr := c.GenerateImage(ctx, res.AccessToken, sres.Token, ck, model, warmPrompt, warmRatio, warmRes, nil, true)
		t.Logf("attempt %d: err=%v bytes=%d meta=%v", att, gerr, len(data), meta)
		if gerr == nil {
			_ = os.WriteFile(`F:\vivid2api\_vm_warm_ok.png`, data, 0o644)
			return
		}
		if !strings.Contains(gerr.Error(), "408") {
			return
		}
		time.Sleep(15 * time.Second)
	}
}
