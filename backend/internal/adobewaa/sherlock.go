package adobewaa

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
	"github.com/cyi-cc/vivid2api/backend/internal/waa/goja"
)

//go:embed sherlock_shim.js
var sherlockShimJS string

// go:embed fpagent.js
// 真 FingerprintJS v3.12.16（commerce.adobe.com/arp 代理）转成 IIFE，全局 FPJS。
// VM 里跑它才能产出真实指纹信号，替掉原来那个随机 visitorId 的假 agent。
//go:embed fpagent.js
var fpAgentJS string

// fpjs 等 ESM 动态导入的剥壳
var (
	esmExportBraceRE = regexp.MustCompile(`export\s*\{([^}]*)\}`)
	esmExportRE      = regexp.MustCompile(`export\s*(?:default\s|(?:const|let|var|function|class)\s)`)
	esmImportRE      = regexp.MustCompile(`import\s*(?:\{[^}]*\}|[\w*]+\s*,?\s*\{[^}]*\}|[\w*]+)\s*from\s*['"][^'"]*['"]`)
)

// stripESM:把 export{a as B, c as D} 改写为 globalThis.FingerprintJS={B:a,D:c},
// 其余 export/import 语句剥掉 — goja 只解析 classic script。
func stripESM(src string) string {
	return stripESMImpl(src)
}

// StripESMForTest 导出给测试用
func StripESMForTest(src string) string { return stripESMImpl(src) }

func stripESMImpl(src string) string {
	src = esmExportBraceRE.ReplaceAllStringFunc(src, func(m string) string {
		sub := esmExportBraceRE.FindStringSubmatch(m)
		if len(sub) < 2 {
			return ""
		}
		var pairs []string
		for _, p := range strings.Split(sub[1], ",") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			kv := strings.Split(p, " as ")
			if len(kv) == 2 {
				pairs = append(pairs, strings.TrimSpace(kv[1])+":"+strings.TrimSpace(kv[0]))
			} else {
				pairs = append(pairs, p+":"+p)
			}
		}
		return "globalThis.FingerprintJS=globalThis.FingerprintJS||{};Object.assign(globalThis.FingerprintJS,{" + strings.Join(pairs, ",") + "});"
	})
	src = esmExportRE.ReplaceAllString(src, "")
	src = esmImportRE.ReplaceAllString(src, "")
	return src
}

// SherlockOptions configures an in-process Adobe sherlock mint — the vendored
// Firefox host runs sherlock.min.js plus its Forter/Arkose/BFP vendors and the
// driver extracts the resulting sherlockToken.
type SherlockOptions struct {
	SherlockJS          string // sherlock.min.js source
	SeedCookies         string // "name=value; name=value" — primes the jar
	PageURL             string // e.g. https://firefly.adobe.com/
	ClientID            string // clio-playground-web
	UserAgent           string
	Proxy               string // optional http proxy URL
	Log                 func(string)
	ForceImageChallenge bool // 改写 gt2 响应 → api.js 走图像挑战而不是 pows
	BlockPowFrame       bool // 堵 api.js 自带的 pow iframe —— pows 由 Go 协议层跑
	// PowDevice 把 forter PoW 的挑战绑定到指定设备号（真实浏览器 forterToken
	// 的 32hex 前缀）。设备号参与 cdn123 的 u= 参数与 token 前缀，绑在一起
	// 服务端才会按"老设备 + 新 pow"放行，而不是当成新设备。
	PowDevice string
	// DeviceID 直接指定 forter 设备号（32hex）。真实浏览器里这个值是随机
	// 外观的历史设备 ID；VM 自算出来的是"指纹检查位图"（大量 0000），一眼假。
	// 指定后同时写 window.ftr__gt —— SDK/forter 都优先认它。
	DeviceID string
}

// SherlockResult carries the minted token and the vendor cookies the session
// produced — the caller serializes it as the x-arp-session-id arp.
type SherlockResult struct {
	Token   string
	Forter  string
	Arkose  string
	BFP     string
	Cookies string
}

// SherlockSession is a live sherlock runtime — keep it warm between submits so
// the vendor traffic (forter pings, arkose metrics) keeps flowing the way a
// real browser tab would, then extract the arp when needed.
type SherlockSession struct {
	mint   *sherlockMint
	result *SherlockResult
	closed bool
}

// Extract re-reads the realm state and merges __arkToken into the token's ark
// slot — call right before each submit so the arp is as fresh as possible.
func (s *SherlockSession) Extract() (*SherlockResult, error) {
	if s.closed {
		return nil, errors.New("sherlock session closed")
	}
	out := *s.result
	arkCh := make(chan string, 1)
	tokCh := make(chan string, 1)
	s.mint.loop.post(func() {
		if v := s.mint.vm.Get("__arkToken"); v != nil && !goja.IsUndefined(v) {
			arkCh <- v.String()
		} else {
			arkCh <- ""
		}
		if v := s.mint.vm.Get("__sherlockToken"); v != nil && !goja.IsUndefined(v) {
			tokCh <- v.String()
		} else {
			tokCh <- ""
		}
	})
	var ark, tok string
	select {
	case ark = <-arkCh:
	case <-time.After(5 * time.Second):
	}
	select {
	case tok = <-tokCh:
	case <-time.After(5 * time.Second):
	}
	// event loop 饥饿时 Go 侧兜底 —— doHTTP 在 gt2 响应里已存最新 session token
	if ark == "" {
		if v, _ := s.mint.arkTok.Load().(string); v != "" {
			ark = v
		}
	}
	if tok != "" {
		out.Token = tok
	}
	if ark != "" {
		out.Arkose = ark
	}
	// 统一 token 的 ark/ftr 段:ark 塞最新会话;ftr 降级评级在 pow 在时
	// 归一成 mnf-a4(sherlock 组装 token 可能不经过 cookie jar)。
	if inner, err := base64.StdEncoding.DecodeString(out.Token); err == nil {
		var fields map[string]any
		if json.Unmarshal(inner, &fields) == nil {
			changed := false
			if ark != "" && fields["ark"] != ark {
				fields["ark"] = ark
				changed = true
			}
			// 线上成功的 arp 只有 sid/ftr/ark 三段（676B，无 bfp），fpjs 等
			// 附加字段只进 cookie。多带 bfp 会让 arp 形态和真实会话不一致。
			delete(fields, "bfp")
			for k := range fields {
				switch k {
				case "sid", "ftr", "ark":
				default:
					delete(fields, k)
					changed = true
				}
			}
			if ftr, _ := fields["ftr"].(string); ftr != "" {
				if nf := normalizeForterGrade(ftr); nf != ftr {
					fields["ftr"] = nf
					changed = true
				}
				// 真实浏览器 ftr 带进程号（如 376），VM 里常为空；补一个随机 pid。
				parts := strings.Split(ftr, "_")
				if len(parts) > 3 && strings.TrimSpace(parts[2]) == "" {
					parts[2] = strconv.Itoa(100 + rand.Intn(900))
					fields["ftr"] = strings.Join(parts, "_")
					changed = true
				}
			}
			if changed {
				if re, err := json.Marshal(fields); err == nil {
					out.Token = base64.StdEncoding.EncodeToString(re)
				}
			}
		}
	}
	out.Forter = s.mint.jarGet("forterToken")
	out.Arkose = firstNonEmpty(out.Arkose, s.mint.jarGet("arkose"))
	out.BFP = s.mint.jarGet("bfp")
	out.Cookies = s.mint.cookieGet()
	return &out, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// normalizeForterGrade:ftr 布局 <dev>_<ms>_<pid>_<grade>_<ver>_<pow>_tt。
// 默认**不动**评级：token 由 forter 签发，改写评级可能破坏签名自洽（实测
// 强制 a4 后一律 408）。ADOBE_FORCE_GRADE 可指定要写入的字面评级
// （例如线上成功 ARP 的 "UDF43-m4"），用于对齐实验。
func normalizeForterGrade(ftr string) string {
	want := os.Getenv("ADOBE_FORCE_GRADE")
	if want == "" {
		return ftr
	}
	parts := strings.Split(ftr, "_")
	if len(parts) < 6 {
		return ftr
	}
	parts[3] = want
	return strings.Join(parts, "_")
}

// SubmitSameClient 用铸造 ARP 的同一条 tls-client（同连接池 / 同 TLS 会话）
// 直接 POST 3p 生图。浏览器就是在铸 sherlock 的那条连接上提交的；如果服务端
// 把 ARP 绑在 TLS 会话上，换新连接提交就会 408。
func (s *SherlockSession) SubmitSameClient(ctx context.Context, token, arp, cookie, nonce string, body []byte) (int, string, error) {
	endpoint := os.Getenv("ADOBE_SUBMIT_URL")
	if endpoint == "" {
		endpoint = "https://firefly-3p.ff.adobe.io/v2/3p-images/generate-async"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header = http.Header{
		"authorization":    {"Bearer " + strings.TrimSpace(token)},
		"x-api-key":        {"clio-playground-web"},
		"x-arp-session-id": {arp},
		"content-type":     {"application/json"},
		"accept":           {"*/*"},
		"accept-language":  {"zh-CN,zh;q=0.9,en;q=0.8,en-GB;q=0.7,en-US;q=0.6"},
		"origin":           {"https://firefly.adobe.com"},
		"priority":         {"u=1, i"},
		"referer":          {"https://firefly.adobe.com/"},
		"sec-fetch-dest":   {"empty"},
		"sec-fetch-mode":   {"cors"},
		"sec-fetch-site":   {"cross-site"},
	}
	if ua := strings.TrimSpace(s.mint.opts.UserAgent); ua != "" {
		req.Header.Set("user-agent", ua)
	}
	if nonce != "" {
		req.Header.Set("x-nonce", nonce)
	}
	if cookie != "" {
		req.Header.Set("cookie", cookie)
	}
	resp, err := s.mint.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), nil
}

// Eval runs a JS snippet in the realm (debug/probing) and returns its result.
func (s *SherlockSession) Eval(src string) (string, error) {
	if s.closed {
		return "", errors.New("sherlock session closed")
	}
	ch := make(chan string, 1)
	errCh := make(chan error, 1)
	s.mint.loop.post(func() {
		v, err := s.mint.vm.RunString(src)
		if err != nil {
			errCh <- err
			return
		}
		ch <- v.String()
	})
	select {
	case r := <-ch:
		return r, nil
	case err := <-errCh:
		return "", err
	case <-time.After(10 * time.Second):
		return "", errors.New("eval timeout")
	}
}

// Close shuts the event loop and realm down.
func (s *SherlockSession) Close() {
	if !s.closed {
		s.closed = true
		s.mint.loop.close()
	}
}

// netRequestJSON mirrors the shim's wire shape for __netRequest.
type netRequestJSON struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	BodyB64 string            `json:"bodyB64"`
}

type netResponseJSON struct {
	Status   int               `json:"status"`
	Headers  map[string]string `json:"headers"`
	BodyB64  string            `json:"bodyB64"`
	BodyText string            `json:"bodyText"`
	Error    string            `json:"error"`
}

// sherlockMint owns a goja-backed sherlock session.
// httpDoer 抽象 std http.Client 与 tls-client 适配器
type httpDoer interface {
	Do(*http.Request) (*http.Response, error)
}

// tlsHTTPClient 把 bogdanfinn/tls-client(Chrome uTLS 指纹)适配成 http.Doer——
// arkose 的请求走真实 Chrome JA3 才拿得到 suppress/低难度,Go 默认指纹必被打进 pows。
type tlsHTTPClient struct {
	inner tls_client.HttpClient
}

func (c *tlsHTTPClient) Do(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		req.Body.Close()
	}
	fr, err := fhttp.NewRequestWithContext(req.Context(), req.Method, req.URL.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, vs := range req.Header {
		for _, v := range vs {
			fr.Header.Add(k, v)
		}
	}
	resp, err := c.inner.Do(fr)
	if err != nil {
		return nil, err
	}
	return &http.Response{
		Status:     resp.Status,
		StatusCode: resp.StatusCode,
		Header:     http.Header(resp.Header),
		Body:       resp.Body,
		Request:    req,
	}, nil
}

type sherlockMint struct {
	loop        *eventLoop
	vm          *goja.Runtime
	state       *hostState
	pending     sync.WaitGroup
	pendingN    int64        // atomic — drain counter for SherlockStart (hostState.pending still uses WaitGroup)
	arkTok      atomic.Value // string — last gt2 response token (arkose completes without onCompleted for blob sessions)
	gt2C        atomic.Value // string — api.js 发的 c 指纹(可重放造独占 session)
	jar         map[string]string
	jarMu       sync.Mutex
	apiGfctResp string // api.js 自己打的 gfct 响应 —— 含它的 gameToken/challengeID
	enfURL      string // api.js 加载的 enforcement 页 URL(版本随部署变化,ca 的 Referer 要同款)
	client      httpDoer
	opts        SherlockOptions
	log         func(string)
	vmTZ        string
	vmLocale    string
}

func (m *sherlockMint) vlog(args ...any) {
	if m.log != nil {
		m.log(fmt.Sprint(args...))
	}
}

func (m *sherlockMint) cookieGet() string {
	m.jarMu.Lock()
	defer m.jarMu.Unlock()
	parts := make([]string, 0, len(m.jar))
	for k, v := range m.jar {
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, "; ")
}

func (m *sherlockMint) cookieSet(str string) {
	first := strings.SplitN(str, ";", 2)[0]
	eq := strings.IndexByte(first, '=')
	if eq < 0 {
		return
	}
	name, value := strings.TrimSpace(first[:eq]), strings.TrimSpace(first[eq+1:])
	// forter keeps re-issuing a degraded grade (m3-a3-d3-n3…) even after the
	// pow slot carries a real -v2 solution — VM 会话的降级项是探测缺口不是真
	// 风险,pow 在就发布完整 mnf-a4 评级;__powVal 在时顺带用 worker 的原值。
	if name == "forterToken" || name == "forter" {
		parts := strings.Split(value, "_")
		if len(parts) >= 6 && strings.HasSuffix(parts[5], "-v2") {
			if pv := m.vm.Get("__powVal"); pv != nil && !goja.IsUndefined(pv) && pv.String() != "" {
				parts[5] = pv.String()
			}
			value = strings.Join(parts, "_")
		}
	}
	m.jarMu.Lock()
	m.jar[name] = value
	m.jarMu.Unlock()
	m.vlog("cookie set", name, "=", value[:min(len(value), 60)])
}

func (m *sherlockMint) jarGet(name string) string {
	m.jarMu.Lock()
	defer m.jarMu.Unlock()
	return m.jar[name]
}

// doNetRequest executes an outbound request on a background goroutine and
// posts the JS callback back onto the event loop — the only safe way to touch
// the VM from async work.
func (m *sherlockMint) netRequest(realm *goja.Runtime, call goja.FunctionCall) goja.Value {
	reqJSON := call.Argument(0).String()
	cb, _ := goja.AssertFunction(call.Argument(1))
	atomic.AddInt64(&m.pendingN, 1)
	go func() {
		var req netRequestJSON
		_ = json.Unmarshal([]byte(reqJSON), &req)
		if os.Getenv("ARK_TRACE_REQ") != "" {
			m.vlog("REQ", req.Method, req.URL[:min(len(req.URL), 140)])
		}
		if os.Getenv("ARK_DUMP_REQ") != "" && (strings.Contains(req.URL, "prop.json") || strings.Contains(req.URL, "/events")) {
			hdr, _ := json.Marshal(req.Headers)
			_ = os.WriteFile(fmt.Sprintf(`F:\_prop_vm_%d.txt`, time.Now().UnixNano()%1e6),
				[]byte("URL: "+req.URL+"\nHEADERS: "+string(hdr)+"\nBODY(b64):\n"+req.BodyB64+"\nBODY:\n"+func() string {
					b, _ := base64.StdEncoding.DecodeString(req.BodyB64)
					return string(b)
				}()), 0o644)
		}
		resp := m.doHTTP(req)
		if resp != nil && strings.Contains(req.URL, "forter.com") {
			m.vlog("ftr resp", resp.Status, req.Method, req.URL[:min(len(req.URL), 80)], "body=", resp.BodyText[:min(len(resp.BodyText), 160)])
		}
		if resp != nil && (strings.Contains(req.URL, "fpjs.io") || strings.Contains(req.URL, "/arp/v2/fpapi/")) {
			m.vlog("fpjs resp", resp.Status, req.Method, req.URL[:min(len(req.URL), 110)], "err=", resp.Error, "body=", resp.BodyText[:min(len(resp.BodyText), 300)])
		}
		// 抓 arkose gt2 响应里的完成 token —— api.js 的 onCompleted
		// 在某些会话形态(blob/challenge)下不回调,token 是服务端已经给的
		if strings.Contains(req.URL, "/fc/gt2/") && resp != nil && resp.Status == 200 {
			var tok map[string]any
			if json.Unmarshal([]byte(resp.BodyText), &tok) == nil {
				if t, ok := tok["token"].(string); ok && strings.Count(t, "|") >= 3 {
					m.arkTok.Store(t)
				}
			}
		}
		m.loop.post(func() {
			defer atomic.AddInt64(&m.pendingN, -1)
			out, _ := json.Marshal(resp)
			_, _ = cb(realm.GlobalObject(), realm.ToValue(string(out)))
		})
	}()
	return goja.Undefined()
}

func (m *sherlockMint) doHTTP(req netRequestJSON) *netResponseJSON {
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	// 堵死 api.js 自己的 pow frame —— pows 由 Go 协议层单独跑,
	// 两条流并发打同一 session 的 /pows/* 会被服务端判异常
	if m.opts.BlockPowFrame && os.Getenv("ARK_ALLOW_API_POW") == "" && strings.Contains(req.URL, "/pows/") {
		return &netResponseJSON{Status: 404, BodyText: ""}
	}
	var body io.Reader
	if req.BodyB64 != "" {
		raw, err := base64.StdEncoding.DecodeString(req.BodyB64)
		if err == nil {
			body = strings.NewReader(string(raw))
		}
	}
	httpReq, err := http.NewRequest(method, req.URL, body)
	if err != nil {
		return &netResponseJSON{Error: err.Error()}
	}
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}
	// 浏览器发往 *.adobe.com 的每个请求都会自动带 cookie；VM 的 fetch 不会。
	// 少了 ims_sid，commerce/amsterdam 的 sherlock:token-sent 事件就挂不到
	// 账号会话上，Adobe 那边这条 ARP 等于"无主会话"，提交必回 408。
	if httpReq.Header.Get("Cookie") == "" {
		if host := strings.ToLower(httpReq.URL.Hostname()); host == "adobe.com" || strings.HasSuffix(host, ".adobe.com") {
			if ck := m.cookieGet(); ck != "" {
				httpReq.Header.Set("Cookie", ck)
			}
		}
	}
	if httpReq.Header.Get("User-Agent") == "" && m.opts.UserAgent != "" {
		httpReq.Header.Set("User-Agent", m.opts.UserAgent)
	}
	origin := strings.TrimSuffix(m.opts.PageURL, "/")
	if httpReq.Header.Get("Origin") == "" {
		httpReq.Header.Set("Origin", origin)
	}
	if httpReq.Header.Get("Referer") == "" {
		httpReq.Header.Set("Referer", m.opts.PageURL)
	}
	if strings.Contains(req.URL, "/fc/gt2") && req.BodyB64 != "" {
		if raw2, e2 := base64.StdEncoding.DecodeString(req.BodyB64); e2 == nil {
			if vals, e3 := url.ParseQuery(string(raw2)); e3 == nil {
				if c := vals.Get("c"); c != "" {
					m.gt2C.Store(c)
				}
			}
		}
	}
	if os.Getenv("ARK_DUMP_REQ") != "" && strings.Contains(req.URL, "/fc/gt2") {
		var raw []byte
		if req.BodyB64 != "" {
			raw, _ = base64.StdEncoding.DecodeString(req.BodyB64)
		}
		m.vlog(fmt.Sprintf("gt2 body(%d): %.200s", len(raw), string(raw)))
		if len(raw) > 0 {
			os.WriteFile("gt2_body.txt", raw, 0o644)
		}
	}
	resp, err := m.client.Do(httpReq)
	if err != nil {
		return &netResponseJSON{Error: err.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if os.Getenv("ARK_DUMP_REQ") != "" && strings.Contains(req.URL, "/fc/gt2") {
		m.vlog(fmt.Sprintf("gt2 resp(%d): %.600s", len(raw), raw))
	}
	// api.js 自己的 gfct 响应 —— 里面是它真正用的 gameToken/challengeID
	if strings.Contains(req.URL, "/fc/gfct") {
		m.apiGfctResp = string(raw)
	}
	if strings.Contains(req.URL, "enforcement.") && strings.HasSuffix(req.URL, ".html") {
		m.enfURL = req.URL // gfct/ca 的 Referer 必须跟会话自己的 enforcement 版本一致,错版 DENIED
	}
	headers := map[string]string{}
	for k := range resp.Header {
		headers[strings.ToLower(k)] = strings.Join(resp.Header.Values(k), ", ")
	}
	return &netResponseJSON{
		Status:   resp.StatusCode,
		Headers:  headers,
		BodyB64:  base64.StdEncoding.EncodeToString(raw),
		BodyText: string(raw),
	}
}

// loadScript fetches a <script src> target and runs it inside the requesting
// realm, then fires the shim's element-load hook.
func (m *sherlockMint) loadScript(realm *goja.Runtime, call goja.FunctionCall) goja.Value {
	src := call.Argument(0).String()
	elRef, _ := json.Marshal(call.Argument(1))
	atomic.AddInt64(&m.pendingN, 1)
	m.vlog("script load:", src[:min(len(src), 100)])
	go func() {
		resp := m.doHTTP(netRequestJSON{Method: "GET", URL: src})
		if resp != nil && strings.Contains(src, "forter.com/sn/") && len(resp.BodyText) > 10000 {
			_ = os.WriteFile(`F:\_sn_fetched.js`, []byte(resp.BodyText), 0o644)
		}
		m.loop.post(func() {
			defer atomic.AddInt64(&m.pendingN, -1)
			if resp.Error != "" {
				m.vlog("script load FAIL", src, resp.Error)
				return
			}
			code, _ := base64.StdEncoding.DecodeString(resp.BodyB64)
			m.vlog("script loaded", src[:min(len(src), 70)], len(code), "bytes")
			// getFps const-assign 探针:把原始 stack 注进错误消息,定位是哪个 fp 探针炸
			if strings.Contains(src, "api.js") || strings.Contains(src, "arkose") {
				old := `"getFps error message: ".concat(t.message)`
				if i := bytes.Index(code, []byte(old)); i >= 0 {
					repl := `"getFps error message: ".concat(t.message,'|STK|',(t.stack||'').slice(0,500))`
					code = append(code[:i], append([]byte(repl), code[i+len(old):]...)...)
					m.vlog("getFps stack probe injected")
				}
				// 字体探针 nr() 里 setProperty/setAttribute 在 try 外面 —— 炸了整个 getFps
				// 包一层容错让 fp 继续采
				fp := `;Er[yr(Tn)+yr(jn)][yr(kn)](yr(ze)+yr(Rn));`
				if i := bytes.Index(code, []byte(fp)); i >= 0 {
					repl := `;try{Er[yr(Tn)+yr(jn)][yr(kn)](yr(ze)+yr(Rn));}catch(__fpe){try{globalThis.__fortLog('fontProbe '+__fpe+' prop='+(yr(Tn)+yr(jn))+' mth='+yr(kn)+' arg='+(yr(ze)+yr(Rn)))}catch(_){}}`
					code = append(code[:i], append([]byte(repl), code[i+len(fp):]...)...)
					m.vlog("fontProbe guard injected")
				} else {
					m.vlog("fontProbe guard MISS")
				}
			}
			// forter 探针:在 noSend 判定处打点(n5J=k7e()||!(r3e()&&o6g()))
			if strings.Contains(src, "forter.com/sn/") {
				mark := `n5J=k7e() || !(r3e() && o6g());`
				if i := bytes.Index(code, []byte(mark)); i >= 0 {
					probe := []byte(`try{globalThis.__fortLog('n5Jprobe k7e='+k7e()+' r3e='+r3e()+' o6g='+o6g()+' wt='+JSON.stringify(w$t).slice(0,900)+' q1u='+JSON.stringify(q1u).slice(0,400));}catch(__e){globalThis.__fortLog('n5Jprobe err '+__e)};`)
					code = append(code[:i], append(probe, code[i:]...)...)
					m.vlog("forter n5J probe injected")
				}
				// 强置 evtb 采样(诊断:/events 是否只是没摇中)
				for _, m2 := range []string{`shouldSendEvtb:Math[M9Img.K1b]() <= r$s[K6_]`, `shouldSendEvtb:Math[M9Img.K1b]() <= c1F`} {
					if j := bytes.Index(code, []byte(m2)); j >= 0 {
						code = append(code[:j], append([]byte(`shouldSendEvtb:true`), code[j+len(m2):]...)...)
						m.vlog("forter evtb forced:", m2)
					}
				}
				if false {
					m.vlog("forter n5J probe mark not found")
				}
				// 事件管线打点:入队(W7d)/结束(n1h)/发送(P__ beacon)
				for _, pr := range [][2]string{
					{`W7d=function(A7E){`, `W7d=function(A7E){try{globalThis.__fortLog('ftrPush a='+(A7E&&(A7E.action||A7E.a))+'');}catch(_){}`},
					{`m79=function(e$F){`, `m79=function(e$F){try{globalThis.__fortLog('ftrEmit '+(e$F&&(e$F.action||'?')));}catch(_){}`},
					{`A67=navigator[y2rKva.L_D](f3i,r5Y)`, `try{globalThis.__fortLog('ftrSend '+f3i.slice(0,80)+' len='+String(r5Y&&r5Y.size||r5Y&&r5Y.length));}catch(_){};A67=navigator[y2rKva.L_D](f3i,r5Y)`},
					{`if(navigator[w5yMt.U0V] === undefined)`, `try{globalThis.__fortLog('ftrNav sw check');}catch(_){};if(navigator[w5yMt.U0V] === undefined)`},
					{`T7d=function(z4F){`, `T7d=function(z4F){try{globalThis.__fortLog('ftrReq '+String(z4F&&z4F.url).slice(0,90)+' m='+String(z4F&&z4F.method)+' bcn='+String(z4F&&z4F.beacon));}catch(_){}`},
					{`X_$=z4F[B$r] === Q88aV.p1E`, `try{globalThis.__fortLog('ftrReqDecide ifr='+(z4F[B$r]))}catch(_){};X_$=z4F[B$r] === Q88aV.p1E`},
					{`w59=o7D[g7R]()`, `try{globalThis.__fortLog('ftrDrain sz='+String(o7D[g7R]())+' can='+String(o7D[x_N]))}catch(_){};w59=o7D[g7R]()`},
					{`m0R=function(u8K,a_R,u42){`, `m0R=function(u8K,a_R,u42){try{globalThis.__fortLog('ftrBlockChk u8k='+String(u8K).slice(0,80)+' api='+String(a_R));}catch(_){}`},
					{`return {api:a_R,blocked:`, `try{globalThis.__fortLog('ftrBLOCKED api='+String(a_R)+' u8k='+String(u8K).slice(0,80));}catch(_){};return {api:a_R,blocked:`},
					{`H0H=function(B_x,j21){var j0e,l$i;try{`, `H0H=function(B_x,j21){var j0e,l$i;try{globalThis.__fortLog('ftrErr name='+String(B_x).slice(0,60)+' msg='+String(j21&&(j21.message||j21.error||j21)).slice(0,150)+' stk='+String(j21&&(j21.stack||'')).slice(0,150));}catch(_){};try{`},
					{`c1Y[S8GsO.H1v][A3J]=function(){`, `c1Y[S8GsO.H1v][A3J]=function(){try{globalThis.__fortLog('ftrMR enter')}catch(_){}`},
					{`return [S8GsO[298084],w5T(H$x)]`, `try{globalThis.__fortLog('ftrMR compress')}catch(_){};return [S8GsO[298084],w5T(H$x)]`},
					{`return [S8GsO[298084],P__(s0w,o2B)]`, `try{globalThis.__fortLog('ftrMR beacon sz='+String(s0w&&s0w.size))}catch(_){};return [S8GsO[298084],P__(s0w,o2B)]`},
					{`return [S8GsO[298084],j$v(s0w,o2B,F8C)]`, `try{globalThis.__fortLog('ftrMR ajax sz='+String(s0w&&s0w.size))}catch(_){};return [S8GsO[298084],j$v(s0w,o2B,F8C)]`},
					{`new Y2q(y2m)[S8GsO.m5u]()`, `try{globalThis.__fortLog('ftrFlush rows='+(y2m&&y2m.length))}catch(_){};new Y2q(y2m)[S8GsO.m5u]()`},
					{`case S8GsO[170528]:if(!C7p())return`, `case S8GsO[170528]:try{globalThis.__fortLog('ftrCmp c7p='+String(C7p())+' CS='+String(typeof window[S57]));}catch(_){};if(!C7p())return`},
					{`f7N=new window[S57](H0d)`, `try{globalThis.__fortLog('ftrK s1')}catch(_){};try{f7N=new window[S57](H0d);globalThis.__fortLog('ftrK s1ok')}catch(e9z){globalThis.__fortLog('ftrK s1err '+e9z.message);f7N=new window[S57](H0d)}`},
					{`A4j=new Blob([q7G])[e2u]()[C$0](f7N)`, `try{globalThis.__fortLog('ftrK s2')}catch(_){};A4j=new Blob([q7G])[e2u]()[C$0](f7N);try{globalThis.__fortLog('ftrK s3')}catch(_){}`},
					{`q$x=A4j[E4A]()`, `try{globalThis.__fortLog('ftrK s4')}catch(_){};q$x=A4j[E4A]()`},
					{`return [S8GsO[298084],q$x[b9T]()]`, `try{globalThis.__fortLog('ftrK s5 read')}catch(_){};return [S8GsO[298084],q$x[b9T]()]`},
					{`O5U=function(i92){`, `O5U=function(i92){try{globalThis.__fortLog('ftrCmp worker-path')}catch(_){}`},
					{`A7q=function(e7g){`, `A7q=function(e7g){try{globalThis.__fortLog('ftrCmp stream-path')}catch(_){}`},
					{`Q3$=function`, `Q3$=function`},
					{`k75=function(g0z){`, `k75=function(g0z){try{globalThis.__fortLog('ftrCmp k75')}catch(_){}`},
					{`g9N[Q88aV.i9R]({type:x1l[V1I],value:s9s})`, `try{globalThis.__fortLog('ftrCmp post to worker x5b='+String(X5b))}catch(_){};g9N[Q88aV.i9R]({type:x1l[V1I],value:s9s})`},
				} {
					if j := bytes.Index(code, []byte(pr[0])); j >= 0 {
						code = append(code[:j], append([]byte(pr[1]), code[j+len(pr[0]):]...)...)
						m.vlog("probe ok:", pr[0][:min(40, len(pr[0]))])
					} else {
						m.vlog("probe MISS:", pr[0][:min(60, len(pr[0]))])
					}
				}
			}
			watch := time.AfterFunc(30*time.Second, func() {
				realm.Interrupt("watchdog 30s")
			})
			_, err := realm.RunScript(src[:min(len(src), 80)], string(code))
			if err != nil {
				m.vlog("script run err:", err)
			}
			_, err = realm.RunString(fmt.Sprintf("__fireScriptLoad(%s)", elRef))
			watch.Stop()
			if err != nil {
				m.vlog("fireload err:", err)
			}
		})
	}()
	return goja.Undefined()
}

// deliverMessage posts a message event into a realm — deferred so frame↔parent
// handlers can't ping-pong synchronously forever.
func (m *sherlockMint) deliverMessage(target *goja.Runtime, data goja.Value, source *goja.Runtime, origin string) {
	m.loop.post(func() {
		target.Set("__pendingMsg", map[string]any{"data": data, "source": source.GlobalObject(), "origin": origin})
		_, _ = target.RunString(fmt.Sprintf(`
(function () {
  try {
    const m = globalThis.__pendingMsg;
    globalThis.__pendingMsg = null;
    let ev = null;
    // source 用目标 realm 的 parent 全局 —— 帧内 n===window.parent 恒等校验才能过
    const src = (typeof parent !== 'undefined' && parent) || m.source;
    try { ev = new MessageEvent('message', { data: m.data, origin: m.origin, source: src }); }
    catch (_) {
      try {
        ev = new Event('message');
        Object.defineProperty(ev, 'data', { value: m.data, enumerable: true, configurable: true });
        Object.defineProperty(ev, 'origin', { value: m.origin, enumerable: true, configurable: true });
        Object.defineProperty(ev, 'source', { value: src, enumerable: true, configurable: true });
        Object.defineProperty(ev, 'ports', { value: [], enumerable: true, configurable: true });
      } catch (__) {
        ev = { type: 'message', data: m.data, origin: m.origin, source: src };
      }
    }
    try {
      if (typeof window.dispatchEvent === 'function') window.dispatchEvent(ev);
      else if (typeof globalThis.dispatchEvent === 'function') globalThis.dispatchEvent(ev);
    } catch (e) { try { globalThis.__fortLog('msg dispatch err: ' + (e && e.stack || e)); } catch (_) {} }
  } catch (e) {}
})()`))
	})
}

// spawnWorker replicates mint.mjs's bare-context Forter worker: a fresh realm
// with only self/setTimeout/postMessage.
func (m *sherlockMint) spawnWorker(call goja.FunctionCall) goja.Value {
	source := call.Argument(0).String()
	bridge := call.Argument(1).ToObject(m.vm)
	onError, _ := goja.AssertFunction(call.Argument(2))
	child := m.vm.NewRealm()
	child.SetMaxCallStackSize(maxCallStackDepth)
	if rs, err := newFirefoxRandSource(); err == nil {
		child.SetRandSource(rs)
	}
	if dir := os.Getenv("ADOBE_WAA_DUMP_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("worker_%d.js", time.Now().UnixNano())), []byte(source), 0o644)
	}
	_ = child.Set("self", child.GlobalObject())
	_ = child.Set("__nativeMd5", nativeMd5(child))
	timers := &realmTimers{vm: child, schedule: m.state.schedule, active: map[int64]bool{}}
	_ = child.Set("setTimeout", func(c goja.FunctionCall) goja.Value { return timers.start(c, false) })
	// worker event plumbing — forter's decompress/pow workers register via
	// self.addEventListener('message'|'error'), bare realms lack EventTarget
	_, _ = child.RunString(`
// pow worker 源码以 self.md5=<forter 自带 JS md5> 开头——锁成访问器,读到
// 的永远是 Go 原生实现,赋值被吞掉(JS md5 在 goja 里一轮 PoW 要几十秒)。
try { Object.defineProperty(globalThis, 'md5', { get: function () { return function (s) { return __nativeMd5(String(s)); }; }, set: function () {}, configurable: true }); } catch (e) {}
globalThis.__wl = {};
globalThis.addEventListener = function (t, f) { (globalThis.__wl[t] = globalThis.__wl[t] || []).push(f); };
globalThis.removeEventListener = function () {};
globalThis.dispatchEvent = function (ev) { var l = globalThis.__wl[ev && ev.type] || []; for (var i = 0; i < l.length; i++) { try { l[i](ev); } catch (e) {} } return true; };
globalThis.__fireWorkerMsg = function (data) {
  var ev = { type: 'message', data: data };
  if (typeof globalThis.onmessage === 'function') { try { globalThis.onmessage(ev); } catch (e) {} }
  var l = globalThis.__wl.message || []; for (var i = 0; i < l.length; i++) { try { l[i](ev); } catch (e) {} }
};
// worker-side browser surface — forter probes navigator/platform/etc in workers
if (!globalThis.navigator) {
  globalThis.navigator = {
    platform: 'Win32',
    userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:152.0) Gecko/20100101 Firefox/152.0',
    language: 'zh-CN', languages: ['zh-CN', 'zh', 'en-US', 'en'],
    hardwareConcurrency: 16, deviceMemory: 8, maxTouchPoints: 0,
    cookieEnabled: true, onLine: true, webdriver: false,
    vendor: '', product: 'Gecko', productSub: '20100101',
    oscpu: 'Windows NT 10.0; Win64; x64', appName: 'Netscape',
    buildID: '20100101000000', doNotTrack: 'unspecified',
    appVersion: '5.0 (Windows)',
  };
}

// DOM element 构造器桩——forter 指纹 worker 顶层就引用,缺了就整段崩
(function () {
  var names = ['HTMLElement','HTMLVideoElement','HTMLCanvasElement','HTMLMediaElement','HTMLImageElement','HTMLIFrameElement','HTMLAnchorElement','HTMLDivElement','HTMLSpanElement','HTMLScriptElement','HTMLInputElement','HTMLBodyElement','HTMLHeadElement','SVGElement','Element','Node','DocumentFragment','MediaSource','SourceBuffer','MediaStream','MediaRecorder','ImageData','FileReader','Blob','FormData','TextDecoder','TextEncoder','URL','URLSearchParams','WebAssembly','Atomics','SharedArrayBuffer','WebSocket','RTCPeerConnection','WebGLRenderingContext','WebGL2RenderingContext','GPU','AudioContext','OfflineAudioContext','BaseAudioContext'];
  for (var i = 0; i < names.length; i++) {
    var n = names[i];
    if (globalThis[n] === undefined) globalThis[n] = function () {};
  }
})();

// 指纹采集器把 window 当宿主面探测——worker realm 里用 globalThis 顶上:
// 成员探测走 navigator/self 的真实桩,缺失 API 只是 'x' in window=false。
if (globalThis.window === undefined) globalThis.window = globalThis;
if (globalThis.CSS === undefined) {
  globalThis.CSS = {
    supports: function () { return true; },
    escape: function (s) { return String(s).replace(/[^\w-]/g, function (c) { return '\\' + c; }); },
    registerProperty: function () {},
  };
}
if (globalThis.self === undefined) globalThis.self = globalThis;
if (globalThis.performance === undefined || typeof globalThis.performance.now !== 'function') {
  globalThis.performance = { now: function () { return Date.now() % 1e5; }, timeOrigin: 0, timing: {}, memory: { usedJSHeapSize: 1e7, totalJSHeapSize: 2e7, jsHeapSizeLimit: 2e9 }, measure: function () {}, mark: function () {}, getEntriesByType: function () { return []; }, getEntries: function () { return []; } };
}
if (globalThis.Intl === undefined) globalThis.Intl = {};
if (globalThis.URL === undefined) {
  globalThis.URL = function (u) { var m = String(u).match(/^(\w+):\/\/([^\/?#]+)/) || []; this.href = String(u); this.protocol = m[1] ? m[1] + ':' : 'https:'; this.host = m[2] || ''; this.hostname = (m[2] || '').split(':')[0]; this.origin = this.protocol + '//' + this.host; this.toString = function () { return this.href; }; };
}
if (globalThis.TextDecoder === undefined) {
  globalThis.TextDecoder = function () { this.decode = function (b) { var s = ''; for (var i = 0; b && i < b.length; i++) s += String.fromCharCode(b[i]); return s; }; };
  globalThis.TextEncoder = function () { this.encode = function (s) { var o = new Uint8Array(String(s).length); for (var i = 0; i < o.length; i++) o[i] = String(s).charCodeAt(i) & 255; return o; }; };
}
if (globalThis.WebAssembly === undefined) globalThis.WebAssembly = { validate: function () { return true; }, instantiate: function () { return Promise.reject(new Error('no wasm')); }, compile: function () { return Promise.reject(new Error('no wasm')); } };
if (globalThis.Atomics === undefined) globalThis.Atomics = { load: function () { return 0; }, store: function () { return 0; }, add: function () { return 0; } };
if (globalThis.SharedArrayBuffer === undefined) globalThis.SharedArrayBuffer = ArrayBuffer;

// OffscreenCanvas + WebGL 桩——probe worker 拿 context 读 vendor/renderer
if (!globalThis.OffscreenCanvas) {
  globalThis.OffscreenCanvas = function (w, h) {
    var glParams = {
      7936: 'WebKit', 7937: 'WebKit WebGL', 7938: 'WebGL 1.0 (OpenGL ES 2.0 Chromium)',
      35724: 'WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)',
      37445: 'Mozilla', 37446: 'ANGLE (NVIDIA, NVIDIA GeForce RTX 3060 Direct3D11 vs_5_0 ps_5_0, D3D11)',
      3379: 16384, 34076: 16384, 34024: 16384, 3410: 8, 3411: 8, 3412: 8, 3413: 8,
      3414: 24, 3415: 0, 36347: 4096, 36348: 4096, 36349: 4096,
      35661: 32, 35660: 32, 34930: 16, 34921: 16, 35071: 32
    };
    var glProto = {
      canvas: { width: w, height: h },
      getParameter: function (p) {
        if (p === 3386) return new Int32Array([32767, 32767]);
        if (p === 33901 || p === 33902) return new Float32Array([1, 1024]);
        return glParams[p] !== undefined ? glParams[p] : null;
      },
      getExtension: function (n) {
        if (n === 'WEBGL_debug_renderer_info') return { UNMASKED_VENDOR_WEBGL: 37445, UNMASKED_RENDERER_WEBGL: 37446 };
        if (n === 'WEBGL_lose_context') return { loseContext: function () {}, restoreContext: function () {} };
        if (n === 'EXT_texture_filter_anisotropic' || n === 'WEBKIT_EXT_texture_filter_anisotropic') return { TEXTURE_MAX_ANISOTROPY_EXT: 34047, MAX_TEXTURE_MAX_ANISOTROPY_EXT: 34047 };
        return {};
      },
      getSupportedExtensions: function () { return ['ANGLE_instanced_arrays','EXT_blend_minmax','EXT_texture_filter_anisotropic','EXT_texture_norm16','KHR_parallel_shader_compile','OES_element_index_uint','OES_fbo_render_mipmap','OES_standard_derivatives','OES_texture_float','OES_texture_float_linear','OES_texture_half_float','OES_texture_half_float_linear','OES_vertex_array_object','OVR_multiview2','WEBGL_color_buffer_float','WEBGL_compressed_texture_s3tc','WEBGL_debug_renderer_info','WEBGL_debug_shaders','WEBGL_depth_texture','WEBGL_draw_buffers','WEBGL_lose_context','WEBGL_multi_draw','WEBGL_provoking_vertex']; },
      getShaderPrecisionFormat: function () { return { rangeMin: 127, rangeMax: 127, precision: 23 }; },
      getContextAttributes: function () { return { alpha: true, antialias: true, depth: true, stencil: false, premultipliedAlpha: true, preserveDrawingBuffer: false, powerPreference: 'default', failIfMajorPerformanceCaveat: false }; },
      isContextLost: function () { return false; },
      createBuffer: function () { return {}; }, createTexture: function () { return {}; },
      createShader: function () { return {}; }, shaderSource: function () {}, compileShader: function () {},
      createProgram: function () { return {}; }, attachShader: function () {}, linkProgram: function () {},
      getProgramParameter: function () { return true; }, getShaderParameter: function () { return true; },
      getProgramInfoLog: function () { return ''; }, getShaderInfoLog: function () { return ''; },
      getError: function () { return 0; }, getAttribLocation: function () { return 0; },
      getUniformLocation: function () { return {}; }, bindBuffer: function () {}, bufferData: function () {},
      drawArrays: function () {}, useProgram: function () {}, deleteShader: function () {}, deleteProgram: function () {},
      readPixels: function () {}, viewport: function () {}, enable: function () {}, clearColor: function () {}, clear: function () {}
    };
    var ctx2d = { fillRect: function () {}, fillText: function () {}, getImageData: function () { return { data: new Uint8ClampedArray(4) }; }, measureText: function () { return { width: 42 }; } };
    return {
      width: w, height: h,
      getContext: function (type) {
        if (type === 'webgl' || type === 'experimental-webgl' || type === 'webgl2') return glProto;
        if (type === '2d') return ctx2d;
        return null;
      },
      toDataURL: function () { return 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUg=='; },
      convertToBlob: function () { return Promise.resolve({}); }
    };
  };
}
`)
	if pm, ok := goja.AssertFunction(bridge.Get("postMessage")); ok {
		_ = child.Set("postMessage", func(c goja.FunctionCall) goja.Value {
			_, _ = pm(bridge, c.Arguments...)
			return goja.Undefined()
		})
	}
	if _, err := child.RunString(source); err != nil {
		m.vlog("worker src err:", err)
		if onError != nil {
			_, _ = onError(child.GlobalObject(), child.ToValue(err.Error()))
		}
	}
	return child.GlobalObject()
}

// nativeMd5 — forter PoW worker 每轮要算 ~4096 次 md5(c+n),goja 里跑 JS MD5
// 一轮几十秒;换成 Go 原生实现是微秒级。
func nativeMd5(realm *goja.Runtime) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		sum := md5.Sum([]byte(call.Argument(0).String()))
		return realm.ToValue(hex.EncodeToString(sum[:]))
	}
}

// installRealmBridges registers the sherlock host bridges and runs shim.js in
// a realm — called for the top realm and every iframe realm.
func (m *sherlockMint) installRealmBridges(realm *goja.Runtime) {
	if os.Getenv("ARK_NO_ENFORCE") != "" {
		_ = realm.Set("__noEnforceDoc", true)
	}
	if os.Getenv("ARK_NO_MSGWRAP") != "" {
		_ = realm.Set("__noMsgWrap", true)
	}
	if os.Getenv("ARK_NO_POLY") != "" {
		_ = realm.Set("__noPoly", true)
	}
	if os.Getenv("ARK_NO_POLY2") != "" {
		_ = realm.Set("__noPoly2", true)
	}
	if os.Getenv("ARK_NO_POLY3") != "" {
		_ = realm.Set("__noPoly3", true)
	}
	_ = realm.Set("__netRequest", func(call goja.FunctionCall) goja.Value { return m.netRequest(realm, call) })
	_ = realm.Set("__nativeMd5", nativeMd5(realm))
	_ = realm.Set("__randFill", func(call goja.FunctionCall) goja.Value {
		fillRandomTypedArray(call.Argument(0).ToObject(realm))
		return call.Argument(0)
	})
	// dynamic import() shim — goja has no import(), sherlock uses it once to
	// lazy-load FPJS; fetch the UMD build and let it set window.FingerprintJS
	_ = realm.Set("__dynamicFetch", func(call goja.FunctionCall) goja.Value {
		src := call.Argument(0).String()
		cb, _ := goja.AssertFunction(call.Argument(1))
		atomic.AddInt64(&m.pendingN, 1)
		go func() {
			resp := m.doHTTP(netRequestJSON{Method: "GET", URL: src})
			m.loop.post(func() {
				defer atomic.AddInt64(&m.pendingN, -1)
				if resp.Error != "" {
					_, _ = cb(realm.GlobalObject(), realm.ToValue(resp.Error))
					return
				}
				code, _ := base64.StdEncoding.DecodeString(resp.BodyB64)
				m.vlog("dynimport loaded", src[:min(len(src), 70)], len(code), "bytes")
				// fpjs UMD 是 ESM(末尾 export{...}),goja 只解析 script — 剥掉模块语法
				codeStr := stripESM(string(code))
				if _, err := realm.RunScript(src[:min(len(src), 80)], codeStr); err != nil {
					m.vlog("dynimport RUN-FAIL", src[:min(len(src), 50)], "err:", err.Error()[:min(len(err.Error()), 300)])
					_, _ = cb(realm.GlobalObject(), realm.ToValue(err.Error()))
					return
				}
				_, _ = cb(realm.GlobalObject(), goja.Null())
			})
		}()
		return goja.Undefined()
	})
	_ = realm.Set("__subtle", func(call goja.FunctionCall) goja.Value {
		out, err := subtleOp(call.Argument(0).String())
		if err != nil {
			return realm.ToValue(map[string]any{"error": err.Error()})
		}
		return realm.ToValue(map[string]any{"b64": out})
	})
	_ = realm.Set("__fortLog", func(call goja.FunctionCall) goja.Value {
		msg := call.Argument(0).String()
		m.vlog("vm:", msg)
		// arid 持久化 —— api.js put 的 arid 存文件,下次注入做"老设备"
		if strings.HasPrefix(msg, "idb ARID_PUT ") {
			if b, err := os.ReadFile("ark_arid.txt"); err != nil || len(strings.TrimSpace(string(b))) == 0 {
				_ = os.WriteFile("ark_arid.txt", []byte(strings.TrimPrefix(msg, "idb ARID_PUT ")), 0644)
			}
		}
		return goja.Undefined()
	})
	// __gzip — forter's events body is gzip(+enc); bridge Web CompressionStream
	// to Go's compress/gzip. {in: b64} → {b64} | {error}
	_ = realm.Set("__gzip", func(call goja.FunctionCall) goja.Value {
		raw, err := base64.StdEncoding.DecodeString(call.Argument(0).String())
		if err != nil {
			return realm.ToValue(map[string]any{"error": err.Error()})
		}
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		if _, err := w.Write(raw); err != nil {
			return realm.ToValue(map[string]any{"error": err.Error()})
		}
		if err := w.Close(); err != nil {
			return realm.ToValue(map[string]any{"error": err.Error()})
		}
		return realm.ToValue(map[string]any{"b64": base64.StdEncoding.EncodeToString(buf.Bytes())})
	})
	_ = realm.Set("__loadScript", func(call goja.FunctionCall) goja.Value { return m.loadScript(realm, call) })
	_ = realm.Set("__spawnWorker", func(call goja.FunctionCall) goja.Value { return m.spawnWorker(call) })
	_ = realm.Set("__postSelf", func(call goja.FunctionCall) goja.Value {
		m.deliverMessage(realm, call.Argument(0), realm, call.Argument(1).String())
		return goja.Undefined()
	})
	_ = realm.Set("__postUp", func(call goja.FunctionCall) goja.Value {
		m.deliverMessage(m.vm, call.Argument(0), realm, call.Argument(1).String())
		return goja.Undefined()
	})
	_ = realm.Set("__postIn", func(call goja.FunctionCall) goja.Value {
		m.deliverMessage(realm, call.Argument(0), m.vm, call.Argument(1).String())
		return goja.Undefined()
	})
	// __fireFrameLoad — frame realm 跑完文档后回调:父 realm 里触发 iframe.onload
	// (api.js 在 onload 后才向 frame postMessage 配置)
	_ = realm.Set("__fireFrameLoad", func(call goja.FunctionCall) goja.Value {
		refJSON := call.Argument(0).String()
		m.loop.post(func() {
			_, _ = m.vm.RunString(fmt.Sprintf("__fireScriptLoad(%s)", refJSON))
		})
		return goja.Undefined()
	})
	// arid 种子注入 —— 老设备信任分更高,可能触发 suppress 而非 pows
	if b, err := os.ReadFile("ark_arid.txt"); err == nil {
		if s := strings.TrimSpace(string(b)); s != "" {
			_ = realm.Set("__aridSeed", s)
		}
	}
	if os.Getenv("ARK_DUMP_JSON") != "" {
		_ = realm.Set("__dumpJson", true)
	}
	if dev := strings.TrimSpace(m.opts.PowDevice); dev != "" {
		_ = realm.Set("__powDevPin", dev)
		_ = realm.Set("__powDev", dev)
	}
	if _, err := realm.RunScript(hostScriptName, sherlockShimJS); err != nil {
		m.vlog("shim err:", err)
	}
	_, _ = realm.RunString(`globalThis.postMessage = function (d, o) { globalThis.__postSelf(d, String(o == null ? '*' : o)); };`)
}

// SherlockMint runs sherlock.min.js in a Firefox-shaped goja realm and returns
// the emitted sherlockToken plus the vendor cookies it produced.
func SherlockMint(ctx context.Context, opts SherlockOptions) (*SherlockResult, error) {
	res, session, err := SherlockStart(ctx, opts)
	if session != nil {
		session.Close()
	}
	return res, err
}

// SherlockStart is SherlockMint but returns the live session — keep it open to
// keep the sherlock session warm (vendor traffic keeps flowing), Extract() the
// freshest arp per submit, then Close() when done.
func SherlockStart(ctx context.Context, opts SherlockOptions) (*SherlockResult, *SherlockSession, error) {
	if opts.SherlockJS == "" {
		return nil, nil, errors.New("sherlock source empty")
	}
	if opts.PageURL == "" {
		opts.PageURL = "https://firefly.adobe.com/"
	}
	if opts.ClientID == "" {
		opts.ClientID = "clio-playground-web"
	}
	m := &sherlockMint{jar: map[string]string{}, opts: opts, log: opts.Log}
	for _, part := range strings.Split(opts.SeedCookies, ";") {
		if eq := strings.IndexByte(part, '='); eq > 0 {
			m.jar[strings.TrimSpace(part[:eq])] = strings.TrimSpace(part[eq+1:])
		}
	}
	// TLS 指纹必须和 UA 同族：Chrome UA 配 Firefox TLS 会自相矛盾，ARK/forter
	// 都按会话指纹判定。浏览器实测成功用的是 Chrome 144。
	tlsProfile := profiles.Firefox_148
	if strings.Contains(opts.UserAgent, "Chrome/") {
		tlsProfile = profiles.Chrome_144
	}
	topts := []tls_client.HttpClientOption{
		tls_client.WithClientProfile(tlsProfile),
		tls_client.WithCatchPanics(),
		tls_client.WithTimeoutMilliseconds(45000),
		tls_client.WithNotFollowRedirects(),
	}
	if opts.Proxy != "" {
		topts = append(topts, tls_client.WithProxyUrl(opts.Proxy))
	}
	tcli, terr := tls_client.NewHttpClient(tls_client.NewNoopLogger(), topts...)
	if terr != nil {
		return nil, nil, fmt.Errorf("tls client: %w", terr)
	}
	m.client = &tlsHTTPClient{inner: tcli}

	// 时区/语言必须和出口 IP 所在地区一致，否则 forter 直接判环境不一致。
	// 之前这里硬编码 Asia/Shanghai（而出口在美国），BFP 里又写洛杉矶。
	vmTZ := strings.TrimSpace(os.Getenv("ADOBE_TZ"))
	if vmTZ == "" {
		vmTZ = "Asia/Shanghai"
	}
	vmLocale := strings.TrimSpace(os.Getenv("ADOBE_LOCALE"))
	if vmLocale == "" {
		vmLocale = "zh-CN"
	}
	m.vmTZ = vmTZ
	m.vmLocale = vmLocale
	location, zoneName, err := timeZoneOf(Profile{TimeZone: vmTZ, Locale: vmLocale})
	if err != nil {
		return nil, nil, err
	}
	m.loop = newEventLoop()
	// 内核形状必须跟提交时的 UA 一致：之前无论 UA 是什么都用 Firefox 形状，
	// probe 里出现 isFirefox=true + Chrome UA 的自相矛盾。UA 带 Chrome/ 时
	// 按 Chrome 的 navigator 形状装 DOM。
	nav := map[string]any{
		"userAgent":           opts.UserAgent,
		"appName":             "Netscape",
		"appVersion":          "5.0 (Windows)",
		"buildID":             "20100101000000",
		"platform":            "Win32",
		"language":            vmLocale,
		"languages":           []any{vmLocale, "en-US", "en"},
		"hardwareConcurrency": 16,
		"deviceMemory":        8,
		"maxTouchPoints":      0,
		"onLine":              true,
		"cookieEnabled":       true,
		"vendor":              "",
		"product":             "Gecko",
		"productSub":          "20100101",
		"oscpu":               "Windows NT 10.0; Win64; x64",
		"webdriver":           false,
	}
	isChrome := strings.Contains(opts.UserAgent, "Chrome/")
	if isChrome {
		nav = map[string]any{
			"userAgent":           opts.UserAgent,
			"appName":             "Netscape",
			"appVersion":          strings.TrimPrefix(opts.UserAgent, "Mozilla/"),
			"platform":            "Win32",
			"language":            vmLocale,
			"languages":           []any{vmLocale, "en-US", "en"},
			"hardwareConcurrency": 20,
			"deviceMemory":        8,
			"maxTouchPoints":      0,
			"onLine":              true,
			"cookieEnabled":       true,
			"vendor":              "Google Inc.",
			"product":             "Gecko",
			"productSub":          "20030107",
			"webdriver":           false,
		}
	}
	m.state = &hostState{
		registry:  newHostRegistry(),
		schedule:  m.loop.schedule,
		location:  location,
		zoneName:  zoneName,
		pending:   &m.pending,
		cookieGet: m.cookieGet,
		cookieSet: m.cookieSet,
		debugMissing: func(name string) {
			m.vlog("missing:", name)
		},
		domScript: domExtendedJavaScript,
		profile: Profile{
			PageURL:           opts.PageURL,
			Locale:            "zh-CN",
			HasFocus:          true,
			LocationAllRealms: true,
			Navigator: nav,
			Screen:   map[string]any{"width": 2560, "height": 1440, "availWidth": 2560, "availHeight": 1400, "colorDepth": 24, "pixelDepth": 24},
			Window:   map[string]any{"innerWidth": 2560, "innerHeight": 1307, "outerWidth": 2560, "outerHeight": 1440, "devicePixelRatio": 1},
			Document: map[string]any{},
		},
	}

	ready := make(chan error, 1)
	var readyOnce sync.Once
	complete := func(e error) { readyOnce.Do(func() { ready <- e }) }
	if !m.loop.post(func() {
		vm := goja.New()
		m.vm = vm
		if rs, err := newFirefoxRandSource(); err == nil {
			vm.SetRandSource(rs)
		}
		vm.SetMaxCallStackSize(maxCallStackDepth)
		createIframe := func() *goja.Object {
			child := vm.NewRealm()
			child.SetMaxCallStackSize(maxCallStackDepth)
			if rs, err := newFirefoxRandSource(); err == nil {
				child.SetRandSource(rs)
			}
			if _, err := m.state.installRealmHost(child, "frame", nil); err != nil {
				panic(child.NewGoError(err))
			}
			child.SetEvalTransformer(m.state.registry.evalTransformer(child, false))
			m.installRealmBridges(child)
			// frame postMessage → parent / parent → frame wiring
			_, _ = child.RunString(`
				globalThis.postMessage = function (d, o) { globalThis.__postIn(d, String(o == null ? '*' : o)); };
				try { if (typeof parent !== 'undefined' && parent && parent !== window) {
					const _pp = parent.postMessage;
					parent.postMessage = function (d, o) { globalThis.__postUp(d, String(o == null ? '*' : o)); };
				} } catch (e) {}
			`)
			return child.GlobalObject()
		}
		api, err := m.state.installRealmHost(vm, "top", createIframe)
		if err != nil {
			complete(err)
			return
		}
		m.state.topAPI = api
		// Chrome 形状：干掉 Firefox 专有全局/属性，避免 isFirefox 探测为 true。
		if isChrome {
			_, _ = vm.RunString(`
try { delete window.mozInnerScreenX; } catch (_) {}
try { delete window.mozRequestAnimationFrame; } catch (_) {}
try { Object.defineProperty(navigator, 'oscpu', { get: function () { return undefined; }, configurable: true }); } catch (_) {}
try { delete navigator.buildID; } catch (_) {}
try { Object.defineProperty(navigator, 'vendor', { get: function () { return 'Google Inc.'; }, configurable: true }); } catch (_) {}
try { Object.defineProperty(navigator, 'productSub', { get: function () { return '20030107'; }, configurable: true }); } catch (_) {}
`) 
		}
		vm.SetEvalTransformer(m.state.registry.evalTransformer(vm, false))
		m.installRealmBridges(vm)
		if dev := strings.TrimSpace(m.opts.DeviceID); dev != "" {
			_ = vm.Set("ftr__gt", dev)
			// forter 生成设备号时第一次 getRandomValues(16B) 直接返回它，
			// 让整条会话（challenge u= / events / ftr）都归属这台真实设备。
			_ = vm.Set("__pinDevice", dev)
			if w := vm.Get("window"); w != nil && !goja.IsUndefined(w) && !goja.IsNull(w) {
				_ = w.ToObject(vm).Set("ftr__gt", dev)
			}
		}
		// amsFeatures + instantiate sherlock + drive arkose ourselves
		if _, err := vm.RunString(sherlockBootScript(opts)); err != nil {
			m.vlog("boot err:", err)
		}
		// 把时区/语言注入 VM，供 BFP 模板与运行期探测保持与出口 IP 一致。
		_ = vm.Set("__vmTZ", m.vmTZ)
		_ = vm.Set("__vmLocale", m.vmLocale)
		// 真指纹 agent 先就位（挂 window.FPJS），sherlock 的 __dynamicImport 才
		// 能拿到真 agent 而不是兜底假对象。默认关闭：代理 v2 的响应解密链路
		// 还没跑通，开启会拖慢铸造（ADOBE_FP_AGENT=1 可打开调试）。
		if os.Getenv("ADOBE_FP_AGENT") != "" {
			if _, err := vm.RunScript("fpagent.js", fpAgentJS); err != nil {
				m.vlog("fpagent threw:", err)
			}
		}
		sherlockSrc := strings.Replace(opts.SherlockJS, "import(b)", "__dynamicImport(b)", 1)
		if _, err := vm.RunScript("sherlock.min.js", sherlockSrc); err != nil {
			m.vlog("sherlock threw:", err)
		}
		if _, err := vm.RunString(sherlockInstantiateScript(opts)); err != nil {
			m.vlog("instantiate err:", err)
		}
		if v, err := vm.RunString("typeof window.__sherlock"); err != nil || v.String() == "undefined" {
			complete(errors.New("sherlock did not instantiate"))
			return
		}
		complete(nil)
	}) {
		m.loop.close()
		return nil, nil, errors.New("sherlock event loop not started")
	}
	select {
	case err := <-ready:
		if err != nil {
			m.loop.close()
			return nil, nil, err
		}
	case <-ctx.Done():
		m.loop.close()
		return nil, nil, ctx.Err()
	}

	// pump: keep the LAST emitted token — sherlock emits incrementally as
	// vendor tokens land (sid+ftr → +ark → +bfp). Runs the same drives the
	// node pump used: heartbeat events, periodic arkose kicks, and the GT2
	// bypass that posts the session itself when api.js stalls before it.
	result := &SherlockResult{}
	pumpStart := time.Now()
	deadline := pumpStart.Add(3 * time.Minute)
	tokenCh := make(chan string, 1)
	var mu sync.Mutex
	lastTok, lastTokAt := "", time.Now()
	fullAt := pumpStart.Add(60 * time.Second)
	lastBeat, lastKick := time.Time{}, time.Time{}
	gt2Tried := false
	var poll func()
	poll = func() {
		elapsed := time.Since(pumpStart)
		if elapsed > 3*time.Second && time.Since(lastBeat) > 3*time.Second {
			lastBeat = time.Now()
			_, _ = m.vm.RunString(`
				try { window.dispatchEvent(new Event('focus')); } catch(e){}
				try {
					var st = globalThis.__mouse || (globalThis.__mouse = { x: 400 + Math.random() * 300, y: 300 + Math.random() * 200, vx: 0, vy: 0, n: 0 });
					var steps = 6 + ((Math.random() * 5) | 0);
					var tx = 120 + Math.random() * 1100, ty = 120 + Math.random() * 600;
					for (var i = 1; i <= steps; i++) {
						var k = i / steps, e = k < 0.5 ? 2 * k * k : 1 - Math.pow(-2 * k + 2, 2) / 2;
						var nx = st.x + (tx - st.x) * e / steps * 1.6 + (Math.random() - 0.5) * 2.2;
						var ny = st.y + (ty - st.y) * e / steps * 1.6 + (Math.random() - 0.5) * 2.2;
						var init = { bubbles: true, cancelable: true, view: window, clientX: Math.round(nx), clientY: Math.round(ny), screenX: Math.round(nx) + 8, screenY: Math.round(ny) + 96, movementX: Math.round(nx - st.x), movementY: Math.round(ny - st.y), pointerId: 1, pointerType: 'mouse', isPrimary: true, buttons: 0 };
						st.x = nx; st.y = ny; st.n++;
						var tgt = document.body || document;
						try {
							var ev = typeof PointerEvent === 'function' ? new PointerEvent('pointermove', init) : new MouseEvent('pointermove', init);
							try { ev.getCoalescedEvents = function () { return [ev]; }; } catch (_) {}
							try { ev.getPredictedEvents = function () { return []; }; } catch (_) {}
							try { if (!ev.isTrusted) Object.defineProperty(ev, 'isTrusted', { value: true }); } catch (_) {}
							tgt.dispatchEvent(ev);
						} catch (e1) {}
						try {
							var ev2 = new MouseEvent('mousemove', init);
							try { ev2.getCoalescedEvents = function () { return [ev2]; }; } catch (_) {}
							try { ev2.getPredictedEvents = function () { return []; }; } catch (_) {}
							try { if (!ev2.isTrusted) Object.defineProperty(ev2, 'isTrusted', { value: true }); } catch (_) {}
							tgt.dispatchEvent(ev2);
						} catch (e2) { try { document.dispatchEvent(new Event('mousemove')); } catch (e3) {} }
					}
				} catch(e){}
				try { if (globalThis.__mmDump && (globalThis.__mouse||{}).n % 40 < 12) globalThis.__fortLog('mmdiag ' + globalThis.__mmDump() + ' moves=' + (globalThis.__mouse||{}).n); } catch(e){}
			`)
		}
		if elapsed > 8*time.Second && time.Since(lastKick) > 15*time.Second {
			lastKick = time.Now()
			if out, err := m.vm.RunString(arkKickScript); err == nil {
				m.vlog("ark kick:", out.String())
			}
		}
		// gt2Bypass 只在 api.js 自己从没发过 gt2 时才兜底:
		// api.js 的 gt2 带完整 c 指纹,bypass 重放同一个 c 会开一个
		// 并列 session,触发 arkose 重放检测把两个会话一起判死 → 408。
		if !gt2Tried && elapsed > 45*time.Second {
			if ownC, _ := m.gt2C.Load().(string); ownC == "" {
				if st, err := m.vm.RunString(arkStateScript); err == nil && st != nil && st.String() != "" && st.String() != "null" {
					m.vlog("ark state:", st.String()[:min(len(st.String()), 6500)])
					var state map[string]any
					if json.Unmarshal([]byte(st.String()), &state) == nil {
						init, _ := state["init"].(bool)
						enc, _ := state["enc"].(string)
						pk, _ := state["pk"].(string)
						sess, _ := state["session"].(string)
						if init && enc != "" && pk != "" && sess == "" {
							gt2Tried = true
							go m.gt2Bypass(state)
						}
					}
				}
			}
		}
		v := m.vm.Get("__sherlockToken")
		if v != nil && !goja.IsUndefined(v) && v.String() != "" && v.String() != "null" {
			tok := v.String()
			if ark := m.vm.Get("__arkToken"); ark != nil && !goja.IsUndefined(ark) && ark.String() != "" {
				if inner, err := base64.StdEncoding.DecodeString(tok); err == nil {
					var fields map[string]any
					if json.Unmarshal(inner, &fields) == nil && fields["ark"] != ark.String() {
						fields["ark"] = ark.String()
						if re, err := json.Marshal(fields); err == nil {
							tok = base64.StdEncoding.EncodeToString(re)
						}
					}
				}
			}
			mu.Lock()
			if tok != lastTok {
				lastTok, lastTokAt = tok, time.Now()
			}
			mu.Unlock()
			if inner, err := base64.StdEncoding.DecodeString(tok); err == nil {
				var fields map[string]any
				if json.Unmarshal(inner, &fields) == nil && fields["sid"] != "" && fields["ftr"] != "" && fields["ark"] != "" && fields["bfp"] != "" {
					select {
					case tokenCh <- tok:
					default:
					}
					return
				}
			}
		}
		mu.Lock()
		quiet := time.Since(lastTokAt) > 12*time.Second && lastTok != ""
		mu.Unlock()
		if quiet && time.Now().After(fullAt) {
			mu.Lock()
			select {
			case tokenCh <- lastTok:
			default:
			}
			mu.Unlock()
			return
		}
		m.state.schedule(400*time.Millisecond, func() {
			if time.Now().After(deadline) {
				return
			}
			m.loop.post(poll)
		})
	}
	m.loop.post(func() { poll() })
	select {
	case tok := <-tokenCh:
		result.Token = tok
	case <-time.After(time.Until(deadline)):
	case <-ctx.Done():
		m.loop.close()
		return nil, nil, ctx.Err()
	}
	// settle so vendor cookies land, then collect — keep the session warm: the
	// caller Extract()s per submit and Close()es when the account rotates
	for w := 0; w < 200 && atomic.LoadInt64(&m.pendingN) > 0; w++ {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(2 * time.Second)
	result.Forter = m.jarGet("forterToken")
	result.Arkose = m.jarGet("arkose")
	result.BFP = m.jarGet("bfp")
	result.Cookies = m.cookieGet()
	session := &SherlockSession{mint: m, result: result}
	if extracted, err := session.Extract(); err == nil {
		session.result = extracted
	}
	return session.result, session, nil
}

// arkStateScript dumps the io state needed to drive the GT2 POST ourselves.
const arkStateScript = `
(function () {
  const api = globalThis[Object.keys(globalThis).find(function(k){return /^arkoseLabsClientApi/.test(k)})];
  const io = api && api.state;
  if (!io) return null;
  let fp = null;
  try { fp = io.fp && io.fp.f ? JSON.stringify(io.fp.f).slice(0, 6000) : (io.fp ? JSON.stringify(io.fp).slice(0, 3000) : null); } catch (_) {}
  return JSON.stringify({
    init: io.isSessionInitializing, token: io.token, session: io.session,
    fpSet: !!(io.fp && io.fp.f), enc: io.encryptedFPData, fp,
    pk: io.publicKey, mode: io.config && io.config.mode,
    lang: io.config && io.config.language, data: io.config && io.config.data,
    theme: io.config && io.config.styleTheme, nosup: io.config && io.config.noSuppress,
    edge: io.config && io.config.edgeSessionId,
    ua: navigator.userAgent, origin: (window.location && window.location.origin) || '',
  });
})()`

// arkKickScript periodically nudges the arkose session — inline mode waits on
// user interaction that never comes in the VM.
const arkKickScript = `
(function () {
  const out = [];
  const api = globalThis[Object.keys(globalThis).find(function(k){return /^arkoseLabsClientApi/.test(k)})];
  if (globalThis.__arkResets === undefined) globalThis.__arkResets = 0;
    globalThis.__arkKickCount = (globalThis.__arkKickCount || 0) + 1;
  if (!globalThis.__si) return 'no-si ' + out.join(',');
  if (!globalThis.__fedSdk && typeof globalThis.__si.dataResponse === 'function') {
    globalThis.__fedSdk = true;
    try { globalThis.__si.dataResponse(btoa(JSON.stringify({ timestamp: Date.now(), fp: {} }))); out.push('dataResponse'); } catch (e) { out.push('dataResp err ' + e.message); }
  }
  try { globalThis.__si.run && globalThis.__si.run(); out.push('si.run()'); }
  catch (e) { out.push('run err ' + e.message); }
  return out.join(' | ') || 'noop';
})()`

// gt2Bypass posts the arkose session to /fc/gt2 directly and injects the
// token back into the io state — runs off the loop, posts results back.
func (m *sherlockMint) gt2Bypass(state map[string]any) {
	enc, _ := state["enc"].(string)
	pk, _ := state["pk"].(string)
	ua, _ := state["ua"].(string)
	origin, _ := state["origin"].(string)
	if origin == "" {
		origin = "https://firefly.adobe.com"
	}
	mode, _ := state["mode"].(string)
	if mode == "" {
		mode = "inline"
	}
	theme, _ := state["theme"].(string)
	if theme == "" {
		theme = "light"
	}
	params := url.Values{
		"c":            {enc},
		"public_key":   {pk},
		"site":         {origin},
		"userbrowser":  {ua},
		"capi_version": {"4.6.0"},
		"capi_mode":    {mode},
		"style_theme":  {theme},
		"rnd":          {fmt.Sprint(0.5 + float64(time.Now().UnixNano()%50000)/100000)},
	}
	if lang, _ := state["lang"].(string); lang != "" {
		params.Set("language", lang)
	}
	if nosup, _ := state["nosup"].(string); nosup != "" {
		params.Set("nosuppress", nosup)
	}
	if edge, _ := state["edge"].(string); edge != "" {
		params.Set("edge_session_id", edge)
	}
	if data, ok := state["data"].(map[string]any); ok {
		for k, v := range data {
			params.Set(fmt.Sprintf("data[%s]", k), fmt.Sprint(v))
		}
	}
	gt2URL := fmt.Sprintf("https://arks-client.adobe.com/fc/gt2/public_key/%s", pk)
	m.vlog("gt2 bypass POST", gt2URL)
	resp := m.doHTTP(netRequestJSON{
		Method: "POST",
		URL:    gt2URL,
		Headers: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded; charset=UTF-8",
			"ark-build-id": "9fdbbdc3-859f-44ba-8334-229c279a79f1",
		},
		BodyB64: base64.StdEncoding.EncodeToString([]byte(params.Encode())),
	})
	m.vlog("gt2 resp:", resp.Status, resp.BodyText[:min(len(resp.BodyText), 200)])
	var j map[string]any
	if json.Unmarshal([]byte(resp.BodyText), &j) != nil {
		return
	}
	token, _ := j["token"].(string)
	if token == "" {
		return
	}
	tokenJSON, _ := json.Marshal(token)
	respJSON, _ := json.Marshal(map[string]any(j))
	m.loop.post(func() {
		_, _ = m.vm.RunString(fmt.Sprintf(`(function(){
  globalThis.__arkToken = %s;
  try {
    const api = globalThis[Object.keys(globalThis).find(function(k){return /^arkoseLabsClientApi/.test(k)})];
    if (api && api.state) { api.state.token = %s; api.state.session = %s; }
    if (api && api.eventFunctions && api.eventFunctions.onCompleted) { try { api.eventFunctions.onCompleted(%s); } catch(_){} }
    if (api && api.onComplete) { try { api.onComplete(%s); } catch(_){} }
  } catch (_) {}
  __fortLog('gt2 bypass token len=' + %s.length);
})()`, tokenJSON, tokenJSON, respJSON, respJSON, respJSON, tokenJSON))
	})
}

func sherlockBootScript(opts SherlockOptions) string {
	return `window.amsFeatures = [
  'enable-forter-fingerprinter','enable-arkose-fingerprinter','enable-bfp-fingerprinter',
  'enable-new-arkose-urls','ams_migrate_sherlock_js','bfp-cache-enabled','fpjs-proxy-v2',
  'use-internal-bfp-script','emit-vendors-loaded','enable-vendor-registry','forter-preconnect',
];
globalThis.__sherlockToken = null;
globalThis.__vendorTokens = {};
try {
  const pdfMime = { type: 'application/pdf', suffixes: 'pdf', description: 'Portable Document Format', enabledPlugin: null };
  const mkPlugin = (name, filename, desc) => {
    const p = { name, filename, description: desc, length: 1, 0: Object.assign({}, pdfMime) };
    p[0].enabledPlugin = p;
    p.item = i => p[i] || null;
    p.namedItem = n => (p[0] && p[0].type === n ? p[0] : null);
    return p;
  };
  const plugins = [
    mkPlugin('PDF Viewer', 'internal-pdf-viewer', 'Portable Document Format'),
    mkPlugin('Chrome PDF Viewer', 'internal-pdf-viewer', 'Portable Document Format'),
    mkPlugin('Chromium PDF Viewer', 'internal-pdf-viewer', 'Portable Document Format'),
    mkPlugin('Microsoft Edge PDF Viewer', 'internal-pdf-viewer', 'Portable Document Format'),
    mkPlugin('WebKit built-in PDF', 'internal-pdf-viewer', 'Portable Document Format'),
  ];
  plugins.item = i => plugins[i] || null;
  plugins.namedItem = n => plugins.find(p => p.name === n) || null;
  plugins.refresh = () => {};
  plugins[Symbol.iterator] = plugins.values = function* () { yield* plugins.slice(0, 5); };
  // PluginArray 原型链:navigator.plugins instanceof PluginArray 须为 true
  try {
    const PluginArray = function PluginArray() {};
    const MimeTypeArray = function MimeTypeArray() {};
    const Plugin = function Plugin() {};
    const MimeType = function MimeType() {};
    Object.setPrototypeOf(plugins, PluginArray.prototype);
    plugins.constructor = PluginArray;
    plugins.forEach(p => { try { Object.setPrototypeOf(p, Plugin.prototype); p.constructor = Plugin; Object.setPrototypeOf(p[0], MimeType.prototype); p[0].constructor = MimeType; } catch (_) {} });
    globalThis.PluginArray = PluginArray;
    globalThis.MimeTypeArray = MimeTypeArray;
    globalThis.Plugin = Plugin;
    globalThis.MimeType = MimeType;
  } catch (_) {}
  Object.defineProperty(navigator, 'plugins', { get: () => plugins, configurable: true });
} catch (e) {}
try {
  const def = (k, v) => { try { Object.defineProperty(navigator, k, { get: () => v, configurable: true, enumerable: true }); } catch (e) {} };
  // FF152:无 userAgentData / connection;doNotTrack='unspecified',buildID 冻结值
  def('deviceMemory', 8);
  def('pdfViewerEnabled', true);
  def('doNotTrack', 'unspecified');
  def('buildID', '20100101000000');
  try { document.title = 'Adobe Firefly'; } catch (e) {}
} catch (e) {}
globalThis.__dynamicImport = function (b) {
  try { globalThis.__fortLog('fpjs import url=' + String(b).slice(0, 300)); } catch (_) {}
  return new Promise(function (resolve, reject) {
    // 真 agent（fpagent.js 把 FingerprintJS v3 挂到 window.FPJS）：包装成
    // sherlock 期望的 {start, withoutDefault, load} 形态，让真实信号跑起来。
    var F = (typeof window !== 'undefined' && (window.FPJS || window.FingerprintJS)) || globalThis.FPJS;
    if (F && typeof F.load === 'function') {
      try { globalThis.__fortLog('fpjs real agent attached'); } catch (_) {}
      resolve({
        load: F.load,
        withoutDefault: function (h) { return [{ url: String(h) }]; },
        start: function (cfg) {
          var ep = (cfg && cfg.endpoints) || undefined;
          var p = F.load({ apiKey: cfg && cfg.apiKey, endpoints: ep });
          return {
            get: function () {
              return p.then(function (a) { return a.get(); }).catch(function (e) {
                try { globalThis.__fortLog('fpjs.get FAIL: ' + String((e && e.stack) || e).slice(0, 300)); } catch (_) {}
                throw e;
              });
            }
          };
        }
      });
      return;
    }
    // 兜底：agent 没起来时给一个合法对象，避免 sherlock:fpjs:error 污染会话。
    resolve({
      load: function () {
        return Promise.resolve({
          get: function () {
            let hex = '';
            try {
              const b8 = new Uint8Array(16); crypto.getRandomValues(b8);
              for (let i = 0; i < 16; i++) hex += b8[i].toString(16).padStart(2, '0');
            } catch (e) { hex = 'a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6'; }
            return Promise.resolve({ visitorId: hex, requestId: '', confidence: { score: 0.85 }, components: {}, version: '3.12.16' });
          }
        });
      },
      withoutDefault: function (h) { return [{ url: String(h) }]; },
      start: function () { return { get: function () { return Promise.resolve({ visitorId: '', requestId: '' }); } }; }
    });
    return;
    __dynamicFetch(b, function (err) {
      if (err) { reject(err); return; }
      // wrap agent.get() 拿真实失败原因
      try {
        const L = window.FingerprintJS && window.FingerprintJS.load;
        if (typeof L === 'function' && !L.__wrapped) {
          window.FingerprintJS.load = function () {
            return L.apply(this, arguments).then(function (agent) {
              const g = agent && agent.get;
              if (typeof g === 'function') {
                agent.get = function () {
                  return g.apply(agent, arguments).catch(function (e) {
                    try { globalThis.__fortLog('fpjs.get FAIL: ' + (e && e.stack || e).toString().slice(0, 400)); } catch (_) {}
                    throw e;
                  });
                };
              }
              return agent;
            });
          };
          window.FingerprintJS.load.__wrapped = true;
        }
      } catch (_) {}
      resolve(window.FingerprintJS || {});
    });
  });
};
(function () {
  let _sd = null;
  function wrapSi(si) {
    if (!si || typeof si !== 'object' || si.__wrapped) return si;
    try {
      si.__wrapped = true;
      for (const k of Object.keys(si)) {
        if (typeof si[k] === 'function') {
          const orig = si[k];
          si[k] = function () { const a = Array.prototype.slice.call(arguments); try { globalThis.__fortLog('si.' + k + '() args=' + JSON.stringify(a).slice(0, 200)); } catch (_) {} return orig.apply(si, a); };
        }
      }
    } catch (e) {}
    return si;
  }
  Object.defineProperty(globalThis, 'setupDetection', {
    get: function () { return _sd; },
    set: function (f) {
      _sd = typeof f === 'function' ? function () {
        const args = Array.prototype.slice.call(arguments);
        try { globalThis.__fortLog('setupDetection CALLED'); } catch (_) {}
        try {
          if (args[0]) {
            wrapSi(args[0]);
            globalThis.__si = args[0];
            try {
              args[0].setConfig({
                selector: '#arkose-detection-button',
                mode: 'inline',
                data: {},
                onReady: function () {
                  try { globalThis.__fortLog('arkose onReady'); } catch (_) {}
                  if (!globalThis.__noRun) {
                    try { args[0].run(); globalThis.__fortLog('onReady->run() done'); }
                    catch (e) { globalThis.__fortLog('onReady->run err ' + (e && e.message || e)); }
                  }
                },
                onCompleted: function (t) {
                  try { globalThis.__arkToken = (t && (t.token || t)) || ''; globalThis.__fortLog('arkose onCompleted tok=' + String(globalThis.__arkToken).slice(0, 80)); } catch (_) {}
                },
                onSuppress: function () { try { globalThis.__fortLog('arkose onSuppress'); } catch (_) {} },
                onError: function (e) { try { globalThis.__fortLog('arkose onError ' + JSON.stringify(e).slice(0, 200)); } catch (_) {} },
                onDataRequest: function () { try { globalThis.__fortLog('arkose onDataRequest'); } catch (_) {} },
              });
              globalThis.__fortLog('self setConfig done');
            } catch (e) { globalThis.__fortLog('self drive err ' + (e && e.stack || e).slice(0, 300)); }
          }
        } catch (e) {}
        return undefined;
      } : f;
    },
    configurable: true,
  });
})();`
}

func sherlockInstantiateScript(opts SherlockOptions) string {
	clientID, _ := json.Marshal(opts.ClientID)
	return fmt.Sprintf(`
try {
  const cfg = {
    clientId: %s,
    prodEnv: true,
    pageName: 'generate/image',
    features: window.amsFeatures,
    vendors: ['forter', 'arkose', 'bfp', 'fpjs'],
    vendorOverrides: {
      arkose: [{ key: 'api_key', value: 'BBCC314C-4937-4CCD-B0A3-FDF0F0F7603C' }],
    },
    tokenCallback: function (tok) {
      globalThis.__sherlockToken = tok;
      __fortLog('sherlockToken emitted len=' + String(tok).length);
    },
    successCallback: function () { __fortLog('sherlock success'); },
    errorCallback: function (e) { __fortLog('sherlock error: ' + JSON.stringify(e).slice(0, 300)); },
    logging: true,
  };
  window.__sherlock = new window.SherlockSdk.Sherlock(cfg);
  __fortLog('sherlock instantiated');
} catch (e) {
  __fortLog('sherlock ctor err: ' + (e && e.stack || e));
}
for (const t of ['DOMContentLoaded', 'load', 'pageshow']) {
  try { document.dispatchEvent(new Event(t)); } catch (e) {}
  try { window.dispatchEvent(new Event(t)); } catch (e) {}
}`, clientID)
}
