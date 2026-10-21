package adobewaa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/cyi-cc/vivid2api/backend/internal/waa/goja"
)

// ArkoseOptions — susi 注册用的独立 arkose mint(不跑 sherlock/forter/bfp,
// 只驱动 arks-client api.js:publicSetConfig + publicRunEnforcement)。
type ArkoseOptions struct {
	PublicKey   string // e.g. 436DD567-5435-4B14-89A6-2F1188E11334
	Blob        string // susi captcha blob(jhw/… 发给 data.blob)
	Site        string // default https://auth.services.adobe.com
	PageURL     string
	UserAgent   string
	Proxy       string
	SeedCookies string
	YCKey       string // YesCaptcha clientKey — 仅图像挑战会话需要(按张计费)
	Log         func(string)
}

// ArkoseMint runs a standalone arkose session in the VM — same goja host the
// sherlock mint uses (dom shim, worker realms, crypto, pow driver), minus
// sherlock.min.js. Returns the onCompleted token (sup=1 静默态或挑战态均可).
func ArkoseMint(ctx context.Context, opts ArkoseOptions) (string, error) {
	if opts.PublicKey == "" {
		return "", errors.New("arkose public key required")
	}
	if opts.Site == "" {
		opts.Site = "https://auth.services.adobe.com"
	}
	if opts.PageURL == "" {
		opts.PageURL = opts.Site + "/"
	}
	m := &sherlockMint{
		jar:  map[string]string{},
		opts: SherlockOptions{PageURL: opts.PageURL, UserAgent: opts.UserAgent, Proxy: opts.Proxy, Log: opts.Log},
		log:  opts.Log,
	}
	for _, part := range strings.Split(opts.SeedCookies, ";") {
		if eq := strings.IndexByte(part, '='); eq > 0 {
			m.jar[strings.TrimSpace(part[:eq])] = strings.TrimSpace(part[eq+1:])
		}
	}
	transport := &http.Transport{}
	if opts.Proxy != "" {
		if u, err := url.Parse(opts.Proxy); err == nil {
			transport.Proxy = http.ProxyURL(u)
		}
	}
	m.client = &http.Client{Transport: transport, Timeout: 45 * time.Second}

	location, zoneName, err := timeZoneOf(Profile{TimeZone: "Asia/Shanghai", Locale: "zh-CN"})
	if err != nil {
		return "", err
	}
	m.loop = newEventLoop()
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
			Navigator: map[string]any{
				"userAgent":           opts.UserAgent,
				"appName":             "Netscape",
				"appVersion":          "5.0 (Windows)",
				"platform":            "Win32",
				"language":            "zh-CN",
				"languages":           []any{"zh-CN", "zh", "en-US", "en"},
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
			},
			Screen:   map[string]any{"width": 2560, "height": 1440, "availWidth": 2560, "availHeight": 1400, "colorDepth": 24, "pixelDepth": 24},
			Window:   map[string]any{"innerWidth": 2560, "innerHeight": 1307, "outerWidth": 2560, "outerHeight": 1440, "devicePixelRatio": 1},
			Document: map[string]any{},
		},
	}

	pkJ, _ := json.Marshal(opts.PublicKey)
	siteJ, _ := json.Marshal(opts.Site)
	dataJ := "undefined"
	if opts.Blob != "" {
		if b, _ := json.Marshal(map[string]string{"blob": opts.Blob}); true {
			dataJ = string(b)
		}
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
		vm.SetEvalTransformer(m.state.registry.evalTransformer(vm, false))
		m.installRealmBridges(vm)
		_, _ = vm.RunString(fmt.Sprintf(`
			globalThis.__arkToken = '';
			// api.js data-callback:gi() 每秒轮询 window['__ark_cb'],
			// 出现后注册 frame message listener(hi)并回调 → 完整握手链
			globalThis.__ark_cb = function(api){
				try {
					globalThis.__arkApi = api;
					api.setConfig({
						publicKey: %s,
						site: %s,
						mode: 'inline',
						selector: '#arkose-detection-button',
						data: %s,
						onCompleted: function(t){ try{globalThis.__arkToken=(t&&(t.token||t))||'';globalThis.__fortLog('arkose onCompleted tok='+String(globalThis.__arkToken).slice(0,60));}catch(_){}},
						onSuppress: function(){ try{globalThis.__fortLog('arkose onSuppress');}catch(_){}},
						onError: function(e){ try{globalThis.__fortLog('arkose onError '+JSON.stringify(e).slice(0,1200));}catch(_){}},
						onFailed: function(e){ try{globalThis.__fortLog('arkose onFailed '+JSON.stringify(e).slice(0,1200));}catch(_){}},
					});
					api.run();
				} catch(e){ try{globalThis.__fortLog('ark cb err '+e.message);}catch(_){} }
			};
		`, pkJ, siteJ, dataJ))
		// 拉 api.js 并跑 —— 等价于浏览器 <script src=/v2/<pk>/api.js>
		pkJSON, _ := json.Marshal(opts.PublicKey)
		if _, err := vm.RunString(fmt.Sprintf(`
			(function(){
				const pk = %s;
				globalThis.__arkPk = pk;
				try {
					const s = document.createElement('script');
					s.setAttribute('data-callback', '__ark_cb');
					s.src = 'https://arks-client.adobe.com/v2/' + pk + '/api.js';
					(document.head || document.body || document.documentElement).appendChild(s);
				} catch(e) { globalThis.__fortLog('api.js inject err ' + (e && e.stack || e)); }
			})()`, pkJSON)); err != nil {
			complete(err)
			return
		}
		complete(nil)
	}) {
		m.loop.close()
		return "", errors.New("arkose event loop not started")
	}
	select {
	case err := <-ready:
		if err != nil {
			m.loop.close()
			return "", err
		}
	case <-ctx.Done():
		m.loop.close()
		return "", ctx.Err()
	}

	// pump:等 arkoseLabsClientApi* 出现 → publicSetConfig + publicRunEnforcement;
	// 之后喂 arkKick + gt2Bypass,直到 __arkToken
	cfgScript := fmt.Sprintf(`
		(function(){
			if (globalThis.__arkApi) return 'configured';
			const api = globalThis[Object.keys(globalThis).find(function(k){return /^arkoseLabsClientApi/.test(k)})];
			if (!api || !api.publicSetConfig) return 'wait';
			try {
				api.publicSetConfig({
					publicKey: %s,
					site: %s,
					mode: 'inline',
					selector: '#arkose-detection-button',
					data: %s,
					onCompleted: function(t){ try{globalThis.__arkToken=(t&&(t.token||t))||'';globalThis.__fortLog('arkose onCompleted tok='+String(globalThis.__arkToken).slice(0,60));}catch(_){}},
					onSuppress: function(){ try{globalThis.__fortLog('arkose onSuppress');}catch(_){}},
					onError: function(e){ try{globalThis.__fortLog('arkose onError '+JSON.stringify(e).slice(0,1200));}catch(_){}},
					onFailed: function(e){ try{globalThis.__fortLog('arkose onFailed '+JSON.stringify(e).slice(0,1200));}catch(_){}},
				});
				if (%v) globalThis.__arkNoReset = true;
				api.publicRunEnforcement();
				return 'configured';
			} catch(e){ return 'cfgerr '+String(e); }
		})()`, pkJ, siteJ, dataJ, opts.Blob != "")
	deadline := time.Now().Add(3 * time.Minute)
	arkCh := make(chan string, 1)
	configured := false
	gt2Tried := false
	gameAttempts := 0
	gameSolved := false
	lastGameAt := time.Time{}
	pumpStart := time.Now()
	lastKick := time.Time{}
	// 首个 gt2 token 出现后多等 suppressGrace —— blob 会话的 arkose 要再过
	// 一轮才 suppress;抢跑拿的是 challenge 态 token,createAccount 拒收。
	suppressGrace := 25 * time.Second
	if opts.Blob != "" {
		suppressGrace = 100 * time.Second // frame 要跑 pows+图像,别抢跑发未答 token
	}
	firstTokAt := time.Time{}
	powRes := make(chan bool, 1)
	var poll func()
	pollN := 0
	poll = func() {
		pollN++
		if pollN < 5 || pollN%20 == 0 {
			fmt.Fprintf(os.Stderr, "[dbg] poll #%d configured=%v\n", pollN, configured)
		}
		if time.Now().After(deadline) {
			select {
			case arkCh <- "":
			default:
			}
			return
		}
		if !configured {
			if out, err := m.vm.RunString(cfgScript); err == nil {
				m.vlog("ark cfg:", out.String())
				if out.String() == "configured" {
					configured = true
				}
			} else if pollN < 5 {
				fmt.Fprintf(os.Stderr, "[dbg] cfg err: %v\n", err)
			}
		}
		// onCompleted 给的正式 token —— blob 会话在 bypass 关闭后,
		// 这里只可能是 api.js 真完成(suppress 或游戏已答)
		if v := m.vm.Get("__arkToken"); v != nil && !goja.IsUndefined(v) && v.String() != "" {
			select {
			case arkCh <- v.String():
			default:
			}
			return
		}
		// 游戏答完 → 最新 session token 生效,直接发
		if gameSolved {
			if tok, _ := m.arkTok.Load().(string); tok != "" {
				m.vlog("emit solved session token")
				select {
				case arkCh <- tok:
				default:
				}
				return
			}
		}
		if !firstTokAt.IsZero() && time.Since(firstTokAt) > suppressGrace {
			if tok, _ := m.arkTok.Load().(string); tok != "" {
				select {
				case arkCh <- tok:
				default:
				}
				return
			}
		}
		// 周期性 ark kick —— inline 会话等不到用户交互,得推着它跑 suppress
		if configured && time.Since(lastKick) > 8*time.Second {
			lastKick = time.Now()
			if out, err := m.vm.RunString(arkKickScript); err == nil {
				m.vlog("ark kick:", out.String())
			}
		}
		if configured {
			// blob 会话 = 挑战态:session 拿后在协议层跑 /pows/*(Go 并行 grind)
			// → action=challenge 再跑 /fc/gfct + /fc/ca 图像;answered/done 后
			// 同一 token 生效
			if opts.Blob != "" && !gameSolved && gameAttempts < 8 && time.Since(lastGameAt) > 12*time.Second {
				if tok, _ := m.arkTok.Load().(string); tok != "" {
					gameAttempts++
					lastGameAt = time.Now()
					sess := strings.SplitN(tok, "|", 2)[0]
					m.vlog("pow take-over session=" + sess[:min(len(sess), 30)])
					go func() {
						act, perr := m.solveArkPows(ctx, sess)
						m.vlog(fmt.Sprintf("solvePows act=%s err=%v", act, perr))
						solved := act == "done"
						if act == "challenge" && opts.YCKey != "" {
							ok, gerr := m.SolveArkGame(sess, opts.YCKey)
							m.vlog(fmt.Sprintf("solveGame done ok=%v err=%v", ok, gerr))
							solved = ok
						}
						powRes <- solved
					}()
					// frame 的 fc-script 注入死循环会吃光 CPU —— 拿到 session 后
					// 整个 VM 已不再需要,直接关掉给 Go grind 让路
					m.loop.close()
				}
			}
			// 兜底:io.state 里已有的完整 token
			if tok, err := m.vm.RunString(`
				(function(){
					const api = globalThis[Object.keys(globalThis).find(function(k){return /^arkoseLabsClientApi/.test(k)})];
					const io = api && api.state;
					if (!io) return '';
					const t = io.token || '';
					return t.indexOf('|') >= 0 && t.split('|').length >= 4 ? t : '';
				})()`); err == nil && tok != nil && tok.String() != "" {
				m.arkTok.Store(tok.String())
				if firstTokAt.IsZero() {
					firstTokAt = time.Now()
				}
			}
			if tok, _ := m.arkTok.Load().(string); tok != "" && firstTokAt.IsZero() {
				firstTokAt = time.Now()
			}
		}
		// blob 会话不走 gt2Bypass —— 它会制造一个未答题的假完成 session
		if configured && !gt2Tried && time.Since(pumpStart) > 15*time.Second && opts.Blob == "" {
			if st, err := m.vm.RunString(arkStateScript); err == nil && st != nil && st.String() != "" && st.String() != "null" {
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
		m.state.schedule(700*time.Millisecond, func() { m.loop.post(poll) })
	}
	m.loop.post(poll)
	for {
		select {
		case tok := <-arkCh:
			m.loop.close()
			if tok == "" {
				return "", errors.New("arkose timeout")
			}
			return tok, nil
		case solved := <-powRes:
			// pows/图像链结果 —— loop 已关,直接按结果发 token
			if !solved {
				continue
			}
			if tok, _ := m.arkTok.Load().(string); tok != "" {
				return tok, nil
			}
		case <-ctx.Done():
			m.loop.close()
			return "", ctx.Err()
		}
	}
}

func pkSlice(b []byte) string { return string(b) }
