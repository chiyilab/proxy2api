package adobe

// 临时线上探针(不与 zz_live_test.go 共享,防并行覆写):
// 端点变体 + 浏览器旧 arp 回放,判断 408 卡在 ARP 闸还是更外层。
//
//   $env:ADOBE_TEST_LIVE=1; $env:ADOBE_TEST_COOKIE_FILE='F:\_adobe_cookie.txt'
//   go test ./internal/provider/adobe -run TestProbeEndpoints -v -count=1
// 不提交此文件。

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"

	fhttp "github.com/bogdanfinn/fhttp"
)

func TestProbeEndpoints(t *testing.T) {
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
	_ = ctx

	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	res, err := c.ExchangeCookie(ctx, string(raw))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	tok := res.AccessToken
	t.Logf("token client_id=%v", decodeJWTPayload(tok)["client_id"])

	payload := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a red apple", "1:1", "4K", nil)[0]
	rawBody, _ := json.Marshal(payload)

	dir, _ := c.newTLSClient()
	post := func(name, u string, hdrs map[string]string) {
		req, _ := fhttp.NewRequest(http.MethodPost, u, bytes.NewReader(rawBody))
		h := fhttp.Header{
			"authorization": {"Bearer " + strings.TrimSpace(tok)},
			"x-api-key":     {c.apiKey},
			"content-type":  {"application/json"},
			"origin":        {"https://firefly.adobe.com"},
			"user-agent":    {dir.fp.userAgent},
		}
		for k, v := range hdrs {
			h[k] = []string{v}
		}
		req.Header = h
		resp, derr := dir.client.Do(req)
		if derr != nil {
			t.Logf("%s: err=%v", name, derr)
			return
		}
		bd, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Logf("%s: %d %.250s", name, resp.StatusCode, bd)
	}

	post("v2-async", submitURL, nil)
	post("v2-sync", "https://firefly-3p.ff.adobe.io/v2/3p-images/generate", nil)
	post("v1-3p-async", "https://firefly-3p.ff.adobe.io/v1/3p-images/generate-async", nil)
	post("v1-images", "https://firefly-3p.ff.adobe.io/v1/images/generate-async", nil)
	post("v2-images", "https://firefly-3p.ff.adobe.io/v2/images/generate-async", nil)

	// 浏览器旧 arp 回放
	if brp, rerr := os.ReadFile(`F:\_browser_arp.txt`); rerr == nil && len(brp) > 50 {
		post("browser-arp", submitURL, map[string]string{"x-arp-session-id": strings.TrimSpace(string(brp))})
	} else {
		t.Logf("no browser arp file: %v", rerr)
	}
}

func TestLiveTokenSubmit(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	tokRaw, err := os.ReadFile(`F:\_tok.txt`)
	if err != nil {
		t.Skip("no F:\\_tok.txt")
	}
	token := strings.TrimSpace(string(tokRaw))
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	src, err := NewPool("").sherlockSource()
	if err != nil {
		t.Fatalf("sherlock src: %v", err)
	}
	t0 := time.Now()
	ua := sherlockUA
	if v := os.Getenv("ADOBE_TEST_UA"); v != "" {
		ua = v
	}
	_, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
		SherlockJS: src, SeedCookies: os.Getenv("ADOBE_TEST_SEED"), PageURL: "https://firefly.adobe.com/",
		ClientID: clioClientID, UserAgent: ua, Proxy: proxy,
		Log: func(m string) {
			low := strings.ToLower(m)
			if strings.Contains(m, "mmdiag") || strings.Contains(m, "BFP") || strings.Contains(m, "FC-RESP") || strings.Contains(m, "FC-REQ") || strings.Contains(low, "fpjs") || strings.Contains(m, "XHR") || strings.Contains(m, "ARPRESP") ||
				strings.Contains(low, "err") || strings.Contains(low, "fail") || strings.Contains(low, "missing") ||
				strings.Contains(low, "undefined") || strings.Contains(low, "exception") || strings.Contains(low, "undefined") {
				t.Logf("[vm %3ds] %s", int(time.Since(t0).Seconds()), m)
			}
		},
	})
	if err != nil {
		t.Fatalf("SherlockStart: %v", err)
	}
	defer sess.Close()
	var arp string
	for i := 0; i < 60; i++ {
		e, _ := sess.Extract()
		if e != nil && e.Token != "" {
			if b, derr := base64.StdEncoding.DecodeString(e.Token); derr == nil {
				var o map[string]any
				if json.Unmarshal(b, &o) == nil {
					if a, _ := o["ark"].(string); a != "" && o["bfp"] != nil && strings.Contains(fmt.Sprint(o["ftr"]), "-v2") {
						arp = e.Token
						break
					}
				}
			}
		}
		time.Sleep(3 * time.Second)
	}
	_ = os.WriteFile(`F:\_vm_arp.txt`, []byte(arp), 0o644)
	t.Logf("arp ready after %s len=%d", time.Since(t0).Round(time.Second), len(arp))
	c := NewClient("", proxy)
	subModel := defaultString(os.Getenv("ADOBE_TEST_MODEL"), "gpt-image-2.5-flare")
	subPrompt := defaultString(os.Getenv("ADOBE_TEST_PROMPT"), "a red apple")
	subRatio := defaultString(os.Getenv("ADOBE_TEST_RATIO"), "1:1")
	subRes := defaultString(os.Getenv("ADOBE_TEST_RESOLUTION"), "1K")
	for att := 0; att < 3; att++ {
		data, meta, gerr := c.GenerateImage(ctx, token, arp, "", subModel, subPrompt, subRatio, subRes, nil, true)
		t.Logf("token-submit attempt %d: err=%v bytes=%d meta=%v", att, gerr, len(data), meta)
		if gerr == nil {
			_ = os.WriteFile(filepath.Join(os.Getenv("TEMP"), "adobe_tok.png"), data, 0o644)
			return
		}
		time.Sleep(10 * time.Second)
	}
}

// TestLiveSameConn:用铸造 ARP 的同一条 tls-client 提交,
// 验证 ARP 是否绑定产生 forter 事件的 TLS 会话。
func TestLiveSameConn(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	tokRaw, err := os.ReadFile(`F:\_tok.txt`)
	if err != nil {
		t.Skip("no tok")
	}
	token := strings.TrimSpace(string(tokRaw))
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	src, err := NewPool("").sherlockSource()
	if err != nil {
		t.Fatalf("src: %v", err)
	}
	t0 := time.Now()
	_, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
		SherlockJS: src, SeedCookies: os.Getenv("ADOBE_TEST_SEED"), PageURL: "https://firefly.adobe.com/",
		ClientID: clioClientID, UserAgent: sherlockUA, Proxy: proxy,
		Log: func(m string) { t.Logf("[vm %3ds] %s", int(time.Since(t0).Seconds()), m) },
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sess.Close()
	var arp string
	for i := 0; i < 60; i++ {
		e, _ := sess.Extract()
		if e != nil && e.Token != "" {
			if b, derr := base64.StdEncoding.DecodeString(e.Token); derr == nil {
				var o map[string]any
				if json.Unmarshal(b, &o) == nil {
					if a, _ := o["ark"].(string); a != "" && o["bfp"] != nil && strings.Contains(fmt.Sprint(o["ftr"]), "-v2") {
						arp = e.Token
						break
					}
				}
			}
		}
		time.Sleep(3 * time.Second)
	}
	t.Logf("arp ready %s len=%d", time.Since(t0).Round(time.Second), len(arp))
	// 会话熟化:让 forter 事件流再跑 90s,期间不断刷新 arp
	if dwell, _ := strconv.Atoi(os.Getenv("ADOBE_TEST_DWELL")); dwell > 0 {
		deadline := time.Now().Add(time.Duration(dwell) * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(10 * time.Second)
			if e, _ := sess.Extract(); e != nil && e.Token != "" {
				arp = e.Token
			}
		}
		t.Logf("dwelled %ds, refreshed arp len=%d", dwell, len(arp))
	}
	for att := 0; att < 3; att++ {
		payloads := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil)
		body, _ := json.Marshal(payloads[0])
		code, resp, serr := sess.SubmitSameClient(ctx, token, arp, "", buildSubmitNonce(token, "a red apple"), body)
		t.Logf("sameconn attempt %d: %d %s err=%v", att, code, clip([]byte(resp), 200), serr)
		if code == 200 {
			return
		}
		time.Sleep(8 * time.Second)
	}
}

// TestLivePageArp:真浏览器铸的 arp + Go tls-client 提交。
// 若 408 → 传输层(TLS/HTTP2)被杀,JS 仿真再真也没用。
func TestLivePageArp(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	tokRaw, err := os.ReadFile(`F:\_tok.txt`)
	if err != nil {
		t.Skip("no tok")
	}
	arpRaw, err := os.ReadFile(`F:\_page_arp.txt`)
	if err != nil {
		t.Skip("no page arp")
	}
	token := strings.TrimSpace(string(tokRaw))
	arp := strings.TrimSpace(string(arpRaw))
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	for att := 0; att < 3; att++ {
		data, meta, gerr := c.GenerateImage(ctx, token, arp, "", "gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil, true)
		t.Logf("pagearp-go attempt %d: err=%v bytes=%d meta=%v", att, gerr, len(data), meta)
		if gerr == nil {
			return
		}
		time.Sleep(5 * time.Second)
	}
}

// TestLiveFPProbe:boot session → eval 诊断,不动 arp
func TestLiveFPProbe(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	src, err := NewPool("").sherlockSource()
	if err != nil {
		t.Fatalf("src: %v", err)
	}
	_, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
		SherlockJS: src, SeedCookies: os.Getenv("ADOBE_TEST_SEED"), PageURL: "https://firefly.adobe.com/",
		ClientID: clioClientID, UserAgent: sherlockUA, Proxy: proxy,
		Log: func(m string) { t.Logf("[vm] %s", m) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	time.Sleep(18 * time.Second)
	// 手动调 fpjs 拿真实错误(异步,写全局再读)
	_, _ = sess.Eval(`(function(){
  globalThis.__fpjsProbe = 'pending';
  try {
    const L = window.FingerprintJS && window.FingerprintJS.load;
    if (!L) { globalThis.__fpjsProbe = 'no FingerprintJS'; return; }
    // XHR spy:记录每次 open/send/status/response 前缀
    globalThis.__xhrSpy=[];
    try {
      const _X=globalThis.XMLHttpRequest;
      globalThis.XMLHttpRequest=function(){
        const x=new _X(), o=x.open, sd=x.send;
        x.open=function(m,u,a){this.__spy={m:m,u:String(u)};return o.apply(this,arguments)};
        x.send=function(b){const sp=this.__spy;const ol=this.onload;
          const fin=function(){try{__xhrSpy.push({u:sp&&sp.u,st:this.status,rs:this.readyState,rt:String(this.responseText||'').slice(0,150),rtype:this.responseType,resp_t:typeof this.response,resp_len:(this.response&&(this.response.byteLength||this.response.length)||0)});}catch(_){}};
          this.addEventListener('loadend',fin);
          return sd.apply(this,arguments)};
        return x;
      };
    } catch(e){}
    Promise.resolve(L()).then(function(a){return a.get()}).then(function(r){
      globalThis.__fpjsProbe = 'OK visitorId=' + (r && r.visitorId);
    }).catch(function(e){
      let d=''; try{d=' name='+e.name+' msg='+String(e.message||'')+' state='+JSON.stringify(e.state||null)+' ctor='+(e.constructor&&e.constructor.name);}catch(_){ }
      globalThis.__fpjsProbe = 'FAIL ' + String(e).slice(0,200) + d + ' |stack| ' + String(e&&e.stack||'').slice(0,400);
    });
  } catch (e) { globalThis.__fpjsProbe = 'THROW ' + (e && (e.stack || String(e))).slice(0, 300); }
})()`)
	time.Sleep(12 * time.Second)
	if pr, perr := sess.Eval(`globalThis.__fpjsProbe || 'none'`); perr == nil {
		t.Logf("FPJS-PROBE: %s", pr[:min(len(pr), 700)])
	}
	if sp, serr := sess.Eval(`JSON.stringify(globalThis.__xhrSpy||[])`); serr == nil {
		t.Logf("XHR-SPY: %s", sp[:min(len(sp), 1200)])
	}
	if tk, terr := sess.Eval(`(function(){try{const t=globalThis.__sherlockToken||'';const o=JSON.parse(atob(t));const ks={};for(const k in o)ks[k]=String(o[k]).length;return JSON.stringify({len:t.length,keys:ks})}catch(e){return 'tokErr '+e}})()`); terr == nil {
		t.Logf("SHLOCK-TOK: %s", tk[:min(len(tk), 400)])
	}
	// 直接探 network 层:POST 到 arp 端点看走不走通
	_, _ = sess.Eval(`(function(){
  globalThis.__netProbe = 'pending';
  fetch('https://commerce.adobe.com/arp/prd5k3mrf', {method:'POST', headers:{'content-type':'application/json'}, body:'{"e":"p"}'})
    .then(function(r){return r.text().then(function(t){globalThis.__netProbe='OK '+r.status+' '+t.slice(0,150)})})
    .catch(function(e){globalThis.__netProbe='FAIL '+(e&&(e.stack||e.message||String(e))).slice(0,300)});
})()`)
	time.Sleep(8 * time.Second)
	if pr, perr := sess.Eval(`globalThis.__netProbe || 'none'`); perr == nil {
		t.Logf("NET-PROBE: %s", pr[:min(len(pr), 500)])
	}
	out, err := sess.Eval(`
(function(){
  const n=navigator,w=window;
  const checks={
    webkitPS: "webkitPersistentStorage" in n,
    webkitTS: "webkitTemporaryStorage" in n,
    vendorGoogle: (n.vendor||"").indexOf("Google")===0,
    vendor: n.vendor,
    webkitResolve: "webkitResolveLocalFileSystemURL" in w,
    BatteryMgr: "BatteryManager" in w,
    webkitMediaStream: "webkitMediaStream" in w,
    webkitSpeechGrammar: "webkitSpeechGrammar" in w,
    chromeInW: "chrome" in w,
    userAgentData: "userAgentData" in n,
    mozAppearance: (function(){try{return CSS.supports("-moz-appearance","none")}catch(e){return "err:"+e}})(),
    CSSexists: typeof CSS,
    cssObj: typeof CSS !== "undefined" ? Object.keys(CSS).join(",") : "none",
    stackSample: (function(){try{null.x()}catch(e){return e.stack}})(),
    InstallTrigger: "InstallTrigger" in w,
    netscapeObj: typeof globalThis.netscape,
    speechVoices: (function(){try{return speechSynthesis.getVoices().length}catch(e){return "no"}})(),
    pluginProtoIntact: (function(){try{return navigator.plugins && PluginArray && (navigator.plugins instanceof PluginArray)}catch(e){return "no PluginArray:"+e}})(),
    webkitKeys: Object.getOwnPropertyNames(n).filter(function(k){return /webkit/i.test(k)}).join(","),
    windowWebkit: Object.getOwnPropertyNames(w).filter(function(k){return /webkit|Battery|SpeechGrammar/i.test(k)}).slice(0,30).join(","),
    typeofExports: typeof exports, typeofModule: typeof module, typeofDefine: typeof define,
    fpjsGT: typeof globalThis.FingerprintJS, fpjsWin: typeof window.FingerprintJS,
    fpjsKeys: (window.FingerprintJS ? Object.keys(window.FingerprintJS) : []).join(","),
    xhrOk: (function(){try{var x=new XMLHttpRequest();return 'ok '+(typeof x)}catch(e){return 'FAIL '+(e&&e.stack||e)}})(),
    urlOk: (function(){try{return 'ok '+new URL('https://x.com/a?b=1').host}catch(e){return 'FAIL '+(e&&e.message||e)}})()
  };
  return JSON.stringify(checks);
})()`)
	t.Logf("DIAG err=%v %s", err, out)
}
