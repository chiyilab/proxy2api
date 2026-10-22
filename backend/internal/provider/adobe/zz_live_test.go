package adobe

// 临时线上探针:用真实 cookie 走 Pool.Generate 全链路验证。
// 用法:
//   $env:ADOBE_TEST_LIVE=1
//   $env:ADOBE_TEST_COOKIE_FILE='F:\image2api\_tmp_cookie_ui_live.txt'
//   $env:ADOBE_TEST_PROXY='http://127.0.0.1:7897'
//   go test ./internal/provider/adobe -run TestLiveGenerate -v -count=1
// 不提交此文件。

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
)

func TestLiveGenerate(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	cookieFile := os.Getenv("ADOBE_TEST_COOKIE_FILE")
	if cookieFile == "" {
		t.Skip("set ADOBE_TEST_COOKIE_FILE")
	}
	raw, err := os.ReadFile(cookieFile)
	if err != nil {
		t.Fatalf("read cookie: %v", err)
	}

	model := os.Getenv("ADOBE_TEST_MODEL")
	if model == "" {
		model = "gpt-image-2.5-flare"
	}
	ratio := os.Getenv("ADOBE_TEST_RATIO")
	if ratio == "" {
		ratio = "1:1"
	}
	res := os.Getenv("ADOBE_TEST_RESOLUTION")
	if res == "" {
		res = "4K"
	}
	prompt := os.Getenv("ADOBE_TEST_PROMPT")
	if prompt == "" {
		prompt = "一只橘猫坐在窗台上晒太阳,写实风格"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Second)
	defer cancel()

	pool := NewPool("")
	rt := AccountRuntime{
		ID:      1,
		Cookie:  string(raw),
		Proxy:   os.Getenv("ADOBE_TEST_PROXY"),
		WorkDir: t.TempDir(),
	}

	// 先探测:cookie→token→profile→积分
	probe, err := pool.Probe(ctx, rt.Cookie, rt.Proxy)
	if err != nil {
		// debug: dump raw exchange payload
		if sess, serr := pool.clientFor(rt.Proxy).newDirectTLSClient(); serr == nil {
			body := "client_id=" + clientID + "&guest_allowed=true&scope=" + "AdobeID%2Cfirefly_api%2Copenid"
			if pl, derr := doCookieExchange(ctx, sess, rt.Cookie, body, "https://new.express.adobe.com"); derr == nil {
				j, _ := json.Marshal(pl)
				t.Logf("raw exchange payload: %s", clip(j, 800))
			} else {
				t.Logf("raw exchange err: %v", derr)
			}
		}
		t.Fatalf("probe failed: %v", err)
	}
	pj, _ := json.Marshal(probe)
	t.Logf("probe: %s", pj)

	// 生成
	t0 := time.Now()
	data, mime, err := pool.Generate(ctx, rt, model, prompt, ratio, res, nil)
	if err != nil {
		t.Fatalf("generate failed after %s: %v", time.Since(t0), err)
	}
	t.Logf("OK %s %s %d bytes", time.Since(t0).Round(time.Second), mime, len(data))

	out := filepath.Join(os.Getenv("TEMP"), "adobe_live_out."+mimeExtForTest(mime))
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatalf("write out: %v", err)
	}
	t.Logf("saved: %s", out)
}

// TestLiveNoARP 纯协议探针:express token + 空 ARP / 合成 ARP 直提 3p 通道,
// 验证不铸 VM 能不能出图。
func TestLiveNoARP(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	cookieFile := os.Getenv("ADOBE_TEST_COOKIE_FILE")
	raw, err := os.ReadFile(cookieFile)
	if err != nil {
		t.Fatalf("read cookie: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	res, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	model := os.Getenv("ADOBE_TEST_MODEL")
	if model == "" {
		model = "gpt-image-2.5-flare"
	}
	for _, arp := range []string{"", "cookie:" + ARPFromCookie(string(raw))} {
		arpVal := strings.TrimPrefix(arp, "cookie:")
		data, meta, gerr := c.GenerateImage(ctx, res.AccessToken, arpVal, string(raw), model,
			"a red apple on a wooden table", "1:1", "2K", nil, true)
		t.Logf("arp=%q → err=%v bytes=%d url=%v", arp[:min(len(arp), 10)], gerr, len(data), meta)
		if gerr == nil {
			break
		}
	}
}

// nativeGT2 纯协议铸一枚 arkose 会话 token(gt2 直发即完成态)。
func nativeGT2(ctx context.Context, pk, site, proxy string) (string, error) {
	form := url.Values{
		"public_key": {pk},
		"site":       {site},
		"rnd":        {"0.5"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://arks-client.adobe.com/fc/gt2/public_key/"+pk, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", site)
	req.Header.Set("Referer", site+"/")
	hc := &http.Client{Timeout: 30 * time.Second}
	if proxy != "" {
		if u, perr := url.Parse(proxy); perr == nil {
			hc.Transport = &http.Transport{Proxy: http.ProxyURL(u)}
		}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var j struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(body, &j) != nil || j.Token == "" {
		return "", fmt.Errorf("gt2 %d: %s", resp.StatusCode, string(body[:min(len(body), 200)]))
	}
	return j.Token, nil
}

// TestLiveGT2Ark 组合实验:VM 铸 sherlockToken + 原生 GT2 ark 段 + cookie 提交。
func TestLiveGT2Ark(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	raw, err := os.ReadFile(os.Getenv("ADOBE_TEST_COOKIE_FILE"))
	if err != nil {
		t.Fatalf("read cookie: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	c := NewClient("", proxy)

	res, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	token := res.AccessToken // clio —— _t_submit2k 配方
	if token == "" {
		token = res.AccessToken
	}
	if tf := os.Getenv("ADOBE_TEST_TOKEN_FILE"); tf != "" {
		if b, rerr := os.ReadFile(tf); rerr == nil {
			var acct struct {
				Token string `json:"ims_access_token"`
			}
			if json.Unmarshal(b, &acct) == nil && acct.Token != "" {
				token = acct.Token
				t.Logf("using acct token client=%v", decodeJWTPayload(token)["client_id"])
			}
		}
	}

	// 并行:VM 铸会话 + 原生 gt2
	type arkRes struct {
		tok string
		err error
	}
	arkCh := make(chan arkRes, 1)
	go func() {
		tok, err := nativeGT2(ctx, "BBCC314C-4937-4CCD-B0A3-FDF0F0F7603C", "https://firefly.adobe.com", proxy)
		arkCh <- arkRes{tok, err}
	}()

	t0 := time.Now()
	sres := &waa.SherlockResult{}
	if os.Getenv("ADOBE_TEST_ARP_FILE") == "" {
		pool := NewPool("")
		rt := AccountRuntime{ID: 1, Cookie: string(raw), Proxy: proxy, WorkDir: t.TempDir()}
		sres, _, err = pool.arpValue(ctx, rt)
		if err != nil {
			t.Fatalf("arpValue: %v", err)
		}
		t.Logf("vm session %s token=%d ark=%v bfp=%v", time.Since(t0).Round(time.Second), len(sres.Token), sres.Arkose != "", sres.BFP != "")
		if inner, derr := base64.StdEncoding.DecodeString(sres.Token); derr == nil {
			t.Logf("vm arp decoded: %s", string(inner[:min(len(inner), 1400)]))
		}
	}

	ar := <-arkCh
	t.Logf("native ark %s len=%d err=%v", time.Since(t0).Round(time.Second), len(ar.tok), ar.err)

	arp := sres.Token
	if os.Getenv("ADOBE_TEST_NATARK") != "" && ar.err == nil {
		inner, derr := base64.StdEncoding.DecodeString(sres.Token)
		if derr == nil {
			var fields map[string]string
			if json.Unmarshal(inner, &fields) == nil {
				fields["ark"] = ar.tok
				re, _ := json.Marshal(fields)
				arp = base64.StdEncoding.EncodeToString(re)
				t.Logf("spliced native ark")
			}
		}
	}

	ck := submitCookie(string(raw), sres.Cookies)
	if liveARP := os.Getenv("ADOBE_TEST_ARP_FILE"); liveARP != "" {
		if b, rerr := os.ReadFile(liveARP); rerr == nil {
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			arp = strings.TrimSpace(lines[len(lines)-1])
			t.Logf("using arp_live len=%d", len(arp))
			// 浏览器铸的 ARP 对应它自己的 forter 设备——cookie 用 warm 版
			if wk := os.Getenv("ADOBE_TEST_WARM_COOKIE"); wk != "" {
				if wb, werr := os.ReadFile(wk); werr == nil {
					ck = submitCookie(string(wb), "")
				}
			}
		}
	}
	res2 := os.Getenv("ADOBE_TEST_RESOLUTION")
	if res2 == "" {
		res2 = "1K"
	}
	data, meta, err := c.GenerateImage(ctx, token, arp, ck, "gpt-image-2.5-flare",
		"a red apple on a wooden table", "1:1", res2, nil, true)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	t.Logf("OK %s %d bytes url=%v", time.Since(t0).Round(time.Second), len(data), meta["image_url"])
}

// TestLiveManualARP 手动链路:先拿 cookie 自带的 sherlockToken(浏览器铸的
// 真 ARP)直接提交,不通再走 VM 铸会话,逐步定位 408 来源。
func TestLiveManualARP(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	cookieFile := os.Getenv("ADOBE_TEST_COOKIE_FILE")
	raw, err := os.ReadFile(cookieFile)
	if err != nil {
		t.Fatalf("read cookie: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Second)
	defer cancel()
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	c := NewClient("", proxy)

	res, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	claims := decodeJWTPayload(res.AccessToken)
	t.Logf("exchange ok client=%v uid=%v scope=%v", claims["client_id"], claims["user_id"], stringValue(claims["scope"]))

	if bal, err := c.FetchCreditsBalance(ctx, res.AccessToken); err == nil {
		t.Logf("credits: %v", bal)
	}

	arp := ARPFromCookie(string(raw))
	t.Logf("cookie arp len=%d", len(arp))

	model := os.Getenv("ADOBE_TEST_MODEL")
	if model == "" {
		model = "gpt-image-2.5-flare"
	}
	res2, _ := c.FetchAccountProfile(ctx, res.AccessToken)
	t.Logf("profile: %v", res2)

	var data []byte
	var meta map[string]any
	err = nil
	if os.Getenv("ADOBE_TEST_VMONLY") != "" {
		err = errors.New("skip cookie arp")
	} else {
		data, meta, err = c.GenerateImage(ctx, res.AccessToken, arp, string(raw), model, "a red apple on a wooden table", "1:1", "4K", nil, true)
	}
	if err != nil {
		t.Logf("cookie-arp submit: %v", err)
	} else {
		t.Logf("cookie-arp submit OK: %d bytes url=%v", len(data), meta["image_url"])
		if len(data) > 0 {
			out := filepath.Join(os.Getenv("TEMP"), "adobe_cookie_arp.png")
			_ = os.WriteFile(out, data, 0o644)
			t.Logf("saved %s", out)
		}
		return
	}

	// cookie ARP 不行 → VM 铸会话:起 VM、按间隔 Extract 看 ark 何时就位、提交
	if os.Getenv("ADOBE_TEST_VM") == "" {
		t.Skip("set ADOBE_TEST_VM=1 for VM mint path")
	}
	pool := NewPool("")
	src, err := pool.sherlockSource()
	if err != nil {
		t.Fatalf("sherlock src: %v", err)
	}
	t0 := time.Now()
	mres, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
		SherlockJS:  src,
		SeedCookies: string(raw),
		PageURL:     "https://firefly.adobe.com/",
		ClientID:    clioClientID,
		UserAgent:   sherlockUA,
		Proxy:       proxy,
		Log:         func(m string) { t.Logf("[vm %3ds] %s", int(time.Since(t0).Seconds()), m) },
	})
	if err != nil {
		t.Fatalf("SherlockStart: %v", err)
	}
	defer sess.Close()
	t.Logf("start took %s ark=%v bfp=%v toklen=%d", time.Since(t0).Round(time.Second), mres.Arkose != "", mres.BFP != "", len(mres.Token))

	// 观察 token 字段随时间变化
	for i := 0; i < 60; i++ {
		time.Sleep(5 * time.Second)
		e, err := sess.Extract()
		if err != nil {
			t.Logf("extract err: %v", err)
			continue
		}
		t.Logf("[t+%3ds] toklen=%d ark=%v bfp=%v", int(time.Since(t0).Seconds()), len(e.Token), e.Arkose != "", e.BFP != "")
		if e.Arkose != "" && e.BFP != "" && os.Getenv("ADOBE_TEST_WAIT") == "" {
			break
		}
	}
	// dump forter 暴露的全局,找事件/buffer 口
	if dump, derr := sess.Eval(`
		(function(){
			const out = {};
			for (const k of Object.keys(window).filter(k => /ftr/i.test(k))) {
				try {
					const v = window[k];
					if (v == null) { out[k] = 'null'; continue; }
					if (typeof v === 'object') {
						const inner = {};
						for (const k2 of Object.keys(v).slice(0, 20)) {
							try { inner[k2] = typeof v[k2] === 'function' ? 'fn' : JSON.stringify(v[k2]).slice(0, 60); } catch (_) { inner[k2] = '?'; }
						}
						out[k] = inner;
					} else out[k] = typeof v;
				} catch (e) { out[k] = 'err:' + e.message; }
			}
			return JSON.stringify(out).slice(0, 4000);
		})()
	`); derr == nil {
		t.Logf("ftr deep: %v", dump)
	}
	if dump, derr := sess.Eval(`
		(function(){
			const keys = Object.keys(window).filter(k => /ftr|fort|event|queue|buffer/i.test(k));
			const out = {};
			for (const k of keys) {
				try { const v = window[k]; out[k] = typeof v === 'object' && v !== null ? ('obj keys:' + Object.keys(v).slice(0,15).join(',')) : String(typeof v); } catch(e) { out[k] = 'err'; }
			}
			return JSON.stringify(out).slice(0, 3000);
		})()
	`); derr == nil {
		t.Logf("ftr globals: %v", dump)
	}
	// forter /events 不发——运行时探针:beacon/Blob/iframe 纯净 XHR/localStorage 可用性
	if dump, derr := sess.Eval(`
		(function(){
			const out = {};
			out.sendBeacon = typeof navigator.sendBeacon;
			out.blob = (function(){ try { new Blob(['x']); return 'ok'; } catch (e) { return 'err:' + String(e).slice(0, 80); } })();
			out.ls = (function(){ try { localStorage.setItem('__t', '1'); return 'v=' + localStorage.getItem('__t'); } catch (e) { return 'err:' + String(e).slice(0, 80); } })();
			try {
				const f = document.createElement('iframe');
				f.hidden = true;
				(document.body || document.documentElement).appendChild(f);
				out.cw = !!f.contentWindow;
				out.cwXHR = f.contentWindow ? typeof f.contentWindow.XMLHttpRequest : 'nocw';
				out.cwNew = (function(){ try { const x = new f.contentWindow.XMLHttpRequest(); return 'ok ' + typeof x; } catch (e) { return 'err:' + String(e).slice(0, 100); } })();
				out.cwBlob = f.contentWindow ? typeof f.contentWindow.Blob : 'nocw';
			} catch (e) { out.frameErr = String(e).slice(0, 120); }
			out.ftrConfig = JSON.stringify(window.ftr__config || null);
			out.visState = document.visibilityState;
			out.hidden = document.hidden;
			out.InstallTrigger = typeof window.InstallTrigger;
			out.chrome = typeof window.chrome;
			out.chromeKeys = (function(){ try { return Object.keys(window.chrome||{}).length; } catch(e){ return -1; } })();
			out.webkitPoint = typeof window.WebkitPoint;
			out.webkitURL = typeof window.webkitURL;
			out.opera = typeof window.opera;
			out.sidebar = typeof window.sidebar;
			out.navVendor = navigator.vendor;
			out.navUA = navigator.userAgent;
			out.styleMoz = (function(){ try { const d=document.createElement('div'); return Object.keys(d.style).filter(k=>/moz/i.test(k)).slice(0,5).join(',')||'none'; } catch(e){ return 'err'; } })();
			out.styleWebkit = (function(){ try { const d=document.createElement('div'); return Object.keys(d.style).filter(k=>/webkit/i.test(k)).length; } catch(e){ return 'err'; } })();
			return JSON.stringify(out);
		})()
	`); derr == nil {
		t.Logf("ftr env probe: %v", dump)
	}
	// forter /events 可能挂卸载冲刷:补 visibilitychange/pagehide/unload 让队列排空
	if _, ferr := sess.Eval(`
		(function(){
			const evs = ['visibilitychange','pagehide','beforeunload','unload'];
			for (const t of evs) {
				try { const ev = { type: t }; document.dispatchEvent && document.dispatchEvent(ev); } catch(_) {}
				try { window.dispatchEvent({ type: t }); } catch(_) {}
				try { (globalThis.dispatchEvent || function(){})({ type: t }); } catch(_) {}
			}
			try { document.dispatchEvent && document.dispatchEvent({ type: 'readystatechange' }); } catch(_) {}
			return 'flushed';
		})()
	`); ferr != nil {
		t.Logf("unload flush eval err: %v", ferr)
	}
	time.Sleep(5 * time.Second)
	// ark 会被 arkose 异步重刷覆盖——等它真正落进 token 再提交
	var e *waa.SherlockResult
	for i := 0; i < 40; i++ {
		e, _ = sess.Extract()
		var obj map[string]any
		if raw2, derr := base64.StdEncoding.DecodeString(e.Token); derr == nil && json.Unmarshal(raw2, &obj) == nil {
			if ark, _ := obj["ark"].(string); ark != "" {
				t.Logf("ark ready at poll %d: %.60s", i, ark)
				break
			}
		}
		time.Sleep(3 * time.Second)
	}
	emitWpt := func(dev string) {
		now := time.Now()
		wpt := map[string]any{
			"wpt": map[string]any{
				"req":  map[string]any{"start": now.UnixMilli() - 900, "duration": 120},
				"nav":  map[string]any{"start": now.UnixMilli() - 2500, "duration": 2500, "type": 1},
				"dom":  map[string]any{"start": now.UnixMilli() - 1600, "duration": 900},
				"load": map[string]any{"start": now.UnixMilli() - 700, "duration": 500},
			},
			"sct": map[string]any{"start": now.UnixMilli() - 1000, "duration": 350},
			"dlt": map[string]any{"start": now.UnixMilli() - 1100, "duration": 60},
		}
		wb, _ := json.Marshal(wpt)
		wreq, _ := http.NewRequest(http.MethodPost, "https://cdn0.forter.com/8a81eebba889/"+dev+"/wpt.json", strings.NewReader(string(wb)))
		wreq.Header.Set("Content-Type", "application/json; charset=utf-8")
		wreq.Header.Set("Origin", "https://firefly.adobe.com")
		wreq.Header.Set("Referer", "https://firefly.adobe.com/")
		hc := &http.Client{Timeout: 20 * time.Second}
		if proxy != "" {
			if u, perr := url.Parse(proxy); perr == nil {
				hc.Transport = &http.Transport{Proxy: http.ProxyURL(u)}
			}
		}
		if wresp, werr := hc.Do(wreq); werr == nil {
			wb2, _ := io.ReadAll(wresp.Body)
			wresp.Body.Close()
			t.Logf("wpt post %d %s", wresp.StatusCode, string(wb2)[:min(120, len(wb2))])
		} else {
			t.Logf("wpt post err: %v", werr)
		}
	}
	// forter 信任信号:VM 不发 events/wpt —— 手工 POST wpt.json(明文时序)
	// 让服务端对这个 forter 设备有"真实页面"记录再提交
	if devArp := e.Token; devArp != "" {
		if raw, derr := base64.StdEncoding.DecodeString(devArp); derr == nil {
			var arpObj map[string]any
			if json.Unmarshal(raw, &arpObj) == nil {
				if ftr, ok := arpObj["ftr"].(string); ok && ftr != "" {
					emitWpt(strings.SplitN(ftr, "_", 2)[0])
				}
			}
		}
	}
	if swap := os.Getenv("ADOBE_TEST_SWAP"); swap != "" {
		var fields map[string]string
		if json.Unmarshal([]byte(swap), &fields) == nil {
			if raw2, derr := base64.StdEncoding.DecodeString(e.Token); derr == nil {
				var obj map[string]any
				if json.Unmarshal(raw2, &obj) == nil {
					for k, v := range fields {
						obj[k] = v
					}
					if re, merr := json.Marshal(obj); merr == nil {
						e.Token = base64.StdEncoding.EncodeToString(re)
						t.Logf("swapped fields: %v", fields)
					}
				}
			}
		}
	}
	if os.Getenv("ADOBE_TEST_DUMP") != "" {
		httpSess, _ := c.newTLSClient()
		for _, ver := range []string{model, "gpt-image-2.5", "gpt-image-1", "gpt-image-1.5", "gpt-image-1.5-flare", "gpt-image-2.5-flare"} {
			payload := BuildImagePayloadCandidates(ver, "a red apple", "1:1", "4K", nil)[0]
			e2, _ := sess.Extract()
			body, pollURL, serr := c.submitImage(ctx, httpSess, res.AccessToken, e2.Token, string(raw), "p", submitURL, payload)
			t.Logf("[ver=%s] err=%v poll=%s body=%.400s", ver, serr, pollURL, string(body))
		}
		return
	}
	if raw2, derr := base64.StdEncoding.DecodeString(e.Token); derr == nil {
		var obj map[string]any
		if json.Unmarshal(raw2, &obj) == nil {
			ftr, _ := obj["ftr"].(string)
			ark, _ := obj["ark"].(string)
			t.Logf("arp fields: sid=%v ftr=%s ark=%.110s bfp=%v", obj["sid"], ftr, ark, obj["bfp"])
		}
	}
	// 408 timeout_error 是仲裁端字面过载/会话冷启动——同会话重试几轮再放弃
	var data2 []byte
	var meta2 map[string]any
	var genErr error
	for att := 0; att < 4; att++ {
		if att > 0 {
			time.Sleep(15 * time.Second)
			if e2, eerr := sess.Extract(); eerr == nil && e2.Token != "" {
				e = e2
			}
		}
		data2, meta2, genErr = c.GenerateImage(ctx, res.AccessToken, e.Token, string(raw), model, "a red apple on a wooden table", "1:1", "4K", nil, true)
		if genErr == nil {
			break
		}
		t.Logf("vm-arp submit attempt %d: %v", att, genErr)
		if !errors.Is(genErr, ErrSession408) {
			return
		}
	}
	if genErr != nil {
		// 对照组:手工裸发——只要 authorization/api-key/origin/ua,不带
		// x-arp-session-id/cookie/x-nonce。如果同样 408,说明端点在更外层拦
		// (限流或某头部信号),与 ARP 质量无关。
		httpSess2, _ := c.newTLSClient()
		payload := BuildImagePayloadCandidates(model, "a red apple", "1:1", "4K", nil)[0]
		rawBody, _ := json.Marshal(payload)
		req, _ := fhttp.NewRequest(http.MethodPost, submitURL, bytes.NewReader(rawBody))
		req.Header = fhttp.Header{
			"authorization":      {"Bearer " + strings.TrimSpace(res.AccessToken)},
			"x-api-key":          {c.apiKey},
			"content-type":       {"application/json"},
			"accept":             {"*/*"},
			"origin":             {"https://firefly.adobe.com"},
			"referer":            {"https://firefly.adobe.com/"},
			"user-agent":         {httpSess2.fp.userAgent},
			"sec-fetch-dest":     {"empty"},
			"sec-fetch-mode":     {"cors"},
			"sec-fetch-site":     {"cross-site"},
			fhttp.HeaderOrderKey: {"accept", "authorization", "content-type", "origin", "referer", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "user-agent", "x-api-key"},
		}
		resp2, derr := httpSess2.client.Do(req)
		if derr != nil {
			t.Logf("bare probe err: %v", derr)
		} else {
			bd, _ := io.ReadAll(resp2.Body)
			resp2.Body.Close()
			t.Logf("bare probe: %d %.300s", resp2.StatusCode, bd)
		}
		// 直连对照:不走代理——隔离代理出口 IP 信誉变量
		httpSess3, _ := c.newDirectTLSClient()
		req3, _ := fhttp.NewRequest(http.MethodPost, submitURL, bytes.NewReader(rawBody))
		req3.Header = fhttp.Header{
			"authorization":      {"Bearer " + strings.TrimSpace(res.AccessToken)},
			"x-api-key":          {c.apiKey},
			"content-type":       {"application/json"},
			"accept":             {"*/*"},
			"origin":             {"https://firefly.adobe.com"},
			"referer":            {"https://firefly.adobe.com/"},
			"user-agent":         {httpSess3.fp.userAgent},
			"sec-fetch-dest":     {"empty"},
			"sec-fetch-mode":     {"cors"},
			"sec-fetch-site":     {"cross-site"},
			fhttp.HeaderOrderKey: {"accept", "authorization", "content-type", "origin", "referer", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "user-agent", "x-api-key"},
		}
		resp3, derr2 := httpSess3.client.Do(req3)
		if derr2 != nil {
			t.Logf("bare-direct probe err: %v", derr2)
		} else {
			bd3, _ := io.ReadAll(resp3.Body)
			resp3.Body.Close()
			t.Logf("bare-direct probe: %d %.300s", resp3.StatusCode, bd3)
		}
		return
	}
	t.Logf("vm-arp submit OK: %d bytes url=%v", len(data2), meta2["image_url"])
	out := filepath.Join(os.Getenv("TEMP"), "adobe_vm_arp.png")
	_ = os.WriteFile(out, data2, 0o644)
	t.Logf("saved %s", out)
}

// TestLiveBareSubmit 轻量探针:只换 token + 裸提 generate-async,
// 判断 408 是 ARP 仲裁还是更外层(IP/账号/头)。
func TestLiveBareSubmit(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	cookieFile := os.Getenv("ADOBE_TEST_COOKIE_FILE")
	if cookieFile == "" {
		t.Skip("set ADOBE_TEST_COOKIE_FILE")
	}
	raw, err := os.ReadFile(cookieFile)
	if err != nil {
		t.Fatalf("read cookie: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	c := NewClient("", proxy)
	res, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	t.Logf("exchange ok tok=%.60s", res.AccessToken)
	payload := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a red apple", "1:1", "4K", nil)[0]
	rawBody, _ := json.Marshal(payload)
	doProbe := func(name string, sess *tlsSession, hdrs map[string]string) {
		req, _ := fhttp.NewRequest(http.MethodPost, submitURL, bytes.NewReader(rawBody))
		h := fhttp.Header{
			"authorization":  {"Bearer " + strings.TrimSpace(res.AccessToken)},
			"x-api-key":      {c.apiKey},
			"content-type":   {"application/json"},
			"accept":         {"*/*"},
			"origin":         {"https://firefly.adobe.com"},
			"referer":        {"https://firefly.adobe.com/"},
			"user-agent":     {sess.fp.userAgent},
			"sec-fetch-dest": {"empty"},
			"sec-fetch-mode": {"cors"},
			"sec-fetch-site": {"cross-site"},
		}
		for k, v := range hdrs {
			h[k] = []string{v}
		}
		order := []string{"accept", "authorization", "content-type", "cookie", "origin", "referer", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "user-agent", "x-api-key", "x-arp-session-id", "x-nonce", "x-product", "x-request-id"}
		h[fhttp.HeaderOrderKey] = order
		req.Header = h
		resp, derr := sess.client.Do(req)
		if derr != nil {
			t.Logf("%s: err=%v", name, derr)
			return
		}
		bd, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		hdrNote := ""
		for _, k := range []string{"retry-after", "x-request-id", "x-sherlock-*", "ratelimit-limit", "ratelimit-remaining", "x-cdn", "server", "cf-ray", "x-adobe-request-id"} {
			for hk, vv := range resp.Header {
				if strings.EqualFold(hk, k) || (strings.HasSuffix(k, "*") && strings.HasPrefix(strings.ToLower(hk), strings.TrimSuffix(k, "*"))) {
					hdrNote += " " + hk + "=" + vv[0]
				}
			}
		}
		t.Logf("%s: %d %.250s hdrs:%s", name, resp.StatusCode, bd, hdrNote)
	}
	prox, _ := c.newTLSClient()
	dir, _ := c.newDirectTLSClient()
	doProbe("proxy-bare", prox, nil)
	doProbe("direct-bare", dir, nil)
	doProbe("proxy-full", prox, map[string]string{
		"cookie":           string(raw),
		"x-arp-session-id": arpFromCookies(string(raw)),
		"x-product":        c.apiKey,
		"x-request-id":     newUUID(),
		"x-nonce":          buildSubmitNonce(res.AccessToken, "a red apple"),
	})
	doProbe("direct-full", dir, map[string]string{
		"cookie":           string(raw),
		"x-arp-session-id": arpFromCookies(string(raw)),
		"x-product":        c.apiKey,
		"x-request-id":     newUUID(),
		"x-nonce":          buildSubmitNonce(res.AccessToken, "a red apple"),
	})
	// GET 对照:同 endpoint GET 应 405/404——若也 408,arp 闸架在整个 host 上
	{
		req, _ := fhttp.NewRequest(http.MethodGet, submitURL, nil)
		req.Header = fhttp.Header{
			"user-agent":         {dir.fp.userAgent},
			"accept":             {"*/*"},
			fhttp.HeaderOrderKey: {"accept", "user-agent"},
		}
		if resp, err := dir.client.Do(req); err == nil {
			bd, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			t.Logf("GET same-endpoint: %d %.200s", resp.StatusCode, bd)
		} else {
			t.Logf("GET err: %v", err)
		}
	}
	// 也打一个无关路径——host 级 408 还是路径级
	{
		req, _ := fhttp.NewRequest(http.MethodGet, "https://firefly-3p.ff.adobe.io/", nil)
		req.Header = fhttp.Header{"user-agent": {dir.fp.userAgent}, "accept": {"*/*"}, fhttp.HeaderOrderKey: {"accept", "user-agent"}}
		if resp, err := dir.client.Do(req); err == nil {
			bd, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			t.Logf("GET host-root: %d %.200s", resp.StatusCode, bd)
		} else {
			t.Logf("GET root err: %v", err)
		}
	}
}

func arpFromCookies(cookie string) string { return ARPFromCookie(cookie) }

func mimeExtForTest(mime string) string {
	switch mime {
	case "image/jpeg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	default:
		return "png"
	}
}

func TestLiveArkoseMint(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	pk := os.Getenv("ADOBE_TEST_PK")
	if pk == "" {
		pk = "BBCC314C-4937-4CCD-B0A3-FDF0F0F7603C"
	}
	site := os.Getenv("ADOBE_TEST_SITE")
	if site == "" {
		site = "https://firefly.adobe.com"
	}
	tok, err := waa.ArkoseMint(ctx, waa.ArkoseOptions{
		PublicKey: pk,
		Blob:      os.Getenv("ADOBE_TEST_BLOB"),
		Site:      site,
		PageURL:   site + "/",
		Proxy:     os.Getenv("ADOBE_TEST_PROXY"),
		UserAgent: sherlockUA,
		Log:       func(m string) { t.Logf("[ark] %s", m) },
	})
	if err != nil {
		t.Fatalf("ArkoseMint: %v", err)
	}
	t.Logf("ark token: %s", tok)
}
