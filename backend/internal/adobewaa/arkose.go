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
	"sync/atomic"
	"time"

	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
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
		jar: map[string]string{},
		opts: SherlockOptions{
			PageURL: opts.PageURL, UserAgent: opts.UserAgent, Proxy: opts.Proxy, Log: opts.Log,
			ForceImageChallenge: opts.Blob != "" && os.Getenv("ARK_API_SOLVE") != "",
			BlockPowFrame:       opts.Blob != "",
		},
		log: opts.Log,
	}
	for _, part := range strings.Split(opts.SeedCookies, ";") {
		if eq := strings.IndexByte(part, '='); eq > 0 {
			m.jar[strings.TrimSpace(part[:eq])] = strings.TrimSpace(part[eq+1:])
		}
	}
	// arkose 全链 uTLS 必须与会话 UA 同族 —— UA 是 Firefox 时用 Firefox 指纹;
	// Chrome TLS + Firefox UA 的自相矛盾会被 forter 直接判 mnf(降级评级→408)。
	// ARK_TLS_PROFILE 仍可显式覆盖。
	tlsProfile := profiles.Firefox_148
	if strings.Contains(opts.UserAgent, "Chrome/") {
		tlsProfile = profiles.Chrome_144
	}
	if profileName := os.Getenv("ARK_TLS_PROFILE"); profileName != "" {
		if p, ok := profiles.MappedTLSClients[profileName]; ok {
			tlsProfile = p
		}
	}
	topts := []tls_client.HttpClientOption{
		tls_client.WithClientProfile(tlsProfile),
		tls_client.WithCatchPanics(),
		tls_client.WithTimeoutMilliseconds(45000),
	}
	if opts.Proxy != "" {
		topts = append(topts, tls_client.WithProxyUrl(opts.Proxy))
	}
	tcli, terr := tls_client.NewHttpClient(tls_client.NewNoopLogger(), topts...)
	if terr != nil {
		return "", fmt.Errorf("tls client: %w", terr)
	}
	m.client = &tlsHTTPClient{inner: tcli}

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
				"language":            "en-US",
				"languages":           []any{"en-US", "en"},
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
			// DOM 的 document.title 来源不明(bda DT 实测出 "Google AI Studio")——
			// 按真 deeplink.html 页头覆盖,api.js 采集的就是这个字段
			try { document.title = 'Sign in to your Adobe account'; } catch(e){}
			// shim 是 FF152 模板 —— 我们的 UA 是 Edge/Chrome,缺 userAgentData/connection
			// 是明显假信号(bda 实测全 null)。按 Chrome 155 补齐。
			try {
				const uad = {
					brands: [{brand:'Chromium',version:'155'},{brand:'Microsoft Edge',version:'155'},{brand:'Not(A:Brand',version:'24'}],
					mobile: false, platform: 'Windows',
					getHighEntropyValues: function(hints){ return Promise.resolve({brands:this.brands,mobile:false,platform:'Windows',platformVersion:'15.0.0',architecture:'x86',bitness:'64',model:'',uaFullVersion:'155.0.0.0',fullVersionList:[{brand:'Chromium',version:'155.0.0.0'},{brand:'Microsoft Edge',version:'155.0.0.0'},{brand:'Not(A:Brand',version:'24'}]}); },
					toJSON: function(){ return {brands:this.brands,mobile:this.mobile,platform:this.platform}; },
				};
				const defN = function(k,v){ try{ Object.defineProperty(navigator,k,{get:function(){return v},configurable:true}); }catch(e){} };
				defN('userAgentData', uad);
				defN('connection', {downlink: 10, downlinkMax: null, effectiveType: '4g', rtt: 50, saveData: false, type: 'ethernet', onchange: null});
				defN('buildID', undefined);
				defN('doNotTrack', null);
				defN('deviceMemory', 8);
				defN('getBattery', function(){ return Promise.resolve({charging:true,chargingTime:0,dischargingTime:null,level:1}); });
				defN('webkitTemporaryStorage', {queryUsageAndQuota:function(cb){cb(0,2147483648)},requestQuota:function(cb){cb(2147483648)}});
				defN('webkitPersistentStorage', {queryUsageAndQuota:function(cb){cb(0,2147483648)},requestQuota:function(cb){cb(2147483648)}});
			} catch(e){}
			// api.js data-callback:gi() 每秒轮询 window['__ark_cb'],
			// 出现后注册 frame message listener(hi)并回调 → 完整握手链
			globalThis.__ark_cb = function(api){
				try {
					globalThis.__arkApi = api;
					api.setConfig({
						publicKey: %s,
						site: %s,
						mode: 'lightbox',
						language: 'currentLanguage',
						selector: '#arkose-detection-button',
						data: %s,
						onCompleted: function(t){ try{globalThis.__arkToken=(t&&(t.token||t))||'';globalThis.__fortLog('arkose onCompleted tok='+String(globalThis.__arkToken).slice(0,60));}catch(_){}},
						onSuppress: function(){ try{globalThis.__fortLog('arkose onSuppress');}catch(_){}},
						onError: function(e){ try{globalThis.__fortLog('arkose onError '+JSON.stringify(e).slice(0,1200));}catch(_){} try{if(e&&e.error&&e.error.msg)globalThis.__fortLog('arkose errMsg '+String(e.error.msg).slice(0,1400));}catch(_){}},
						onFailed: function(e){ try{globalThis.__fortLog('arkose onFailed '+JSON.stringify(e).slice(0,1200));}catch(_){} try{if(e&&e.error&&e.error.msg)globalThis.__fortLog('arkose failMsg '+String(e.error.msg).slice(0,1400));}catch(_){}},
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
					mode: 'lightbox',
						language: 'currentLanguage',
					selector: '#arkose-detection-button',
					data: %s,
					onCompleted: function(t){ try{globalThis.__arkToken=(t&&(t.token||t))||'';globalThis.__fortLog('arkose onCompleted tok='+String(globalThis.__arkToken).slice(0,60));}catch(_){}},
					onSuppress: function(){ try{globalThis.__fortLog('arkose onSuppress');}catch(_){}},
					onError: function(e){ try{globalThis.__fortLog('arkose onError '+JSON.stringify(e).slice(0,1200));}catch(_){} try{if(e&&e.error&&e.error.msg)globalThis.__fortLog('arkose errMsg '+String(e.error.msg).slice(0,1400));}catch(_){}},
					onFailed: function(e){ try{globalThis.__fortLog('arkose onFailed '+JSON.stringify(e).slice(0,1200));}catch(_){} try{if(e&&e.error&&e.error.msg)globalThis.__fortLog('arkose failMsg '+String(e.error.msg).slice(0,1400));}catch(_){}},
				});
				if (%v) globalThis.__arkNoReset = true;
				api.publicRunEnforcement();
				return 'configured';
			} catch(e){ return 'cfgerr '+String(e); }
		})()`, pkJ, siteJ, dataJ, opts.Blob != "")
	deadline := time.Now().Add(3 * time.Minute)
	if os.Getenv("ARK_LOCAL_SOLVE") != "" {
		deadline = time.Now().Add(25 * time.Minute) // 人工/本地读图要慢得多
	}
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
	lastOwnAt := time.Now()
	// powRes 传 solved 的 session token(api.js 不停 roll 新 session,
	// 解开的未必是 m.arkTok 里最新那个,直接带 token 回来才不会发错)
	powRes := make(chan string, 1)
	var solving int32 // take-over 正在解题 —— suppressGrace 到期也别发未答 token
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
		if !firstTokAt.IsZero() && time.Since(firstTokAt) > suppressGrace && atomic.LoadInt32(&solving) == 0 {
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
			if m.opts.ForceImageChallenge && !gameSolved && gameAttempts < 3 && time.Since(lastGameAt) > 8*time.Second && m.apiGfctResp != "" {
				// api.js 已被改写的 gt2 引向图像挑战 → 它自己打了 gfct,
				// 把答案通过 window.checkAnswer 喂给它,让它亲手完结会话
				gameAttempts++
				lastGameAt = time.Now()
				sessFull := ""
				if tok, _ := m.arkTok.Load().(string); tok != "" {
					sessFull = tok
				}
				if sessFull != "" {
					sess := strings.SplitN(sessFull, "|", 2)[0]
					m.vlog("api-solve take-over session=" + sess[:min(len(sess), 30)])
					ok, gerr := m.SolveViaApiCheck(sessFull, opts.YCKey)
					m.vlog(fmt.Sprintf("apiSolve done ok=%v err=%v", ok, gerr))
					if ok {
						powRes <- sessFull
					} else {
						powRes <- ""
					}
				}
			}
			// 独占 session 线:api.js 的 c 指纹重放 gt2 → 只有我们碰的 session
			// (api.js 自己的 pows/game 不会踩它,session 历史干净)
			ownCap := 40
			if os.Getenv("ARK_LOCAL_SOLVE") != "" {
				ownCap = 0 // 已答的 own 会话 susi 不认(变体全军覆没)—— blob 只认 api.js 自己的 session
			}
			if os.Getenv("ARK_NO_OWN") == "" && ownCap > 0 && !gameSolved && gameAttempts < ownCap && time.Since(lastOwnAt) > 10*time.Second && opts.Blob != "" {
				if c, _ := m.gt2C.Load().(string); c != "" {
					gameAttempts++
					lastOwnAt = time.Now()
					atomic.AddInt32(&solving, 1)
					go func() {
						defer atomic.AddInt32(&solving, -1)
						tok, gerr := m.ownGt2(opts.PublicKey, opts.Site, opts.Blob, c)
						if gerr != nil || tok == "" {
							m.vlog(fmt.Sprintf("ownGt2 err=%v tok=%.40s", gerr, tok))
							powRes <- ""
							return
						}
						sess := strings.SplitN(tok, "|", 2)[0]
						m.vlog("own session=" + sess[:min(len(sess), 30)])
						act, perr := m.solveArkPows(ctx, sess)
						m.vlog(fmt.Sprintf("own solvePows act=%s err=%v", act, perr))
						solved := act == "done"
						if (act == "challenge" || act == "game") && opts.YCKey != "" {
							ok, gerr := m.SolveArkGame(tok, opts.YCKey)
							m.vlog(fmt.Sprintf("own solveGame ok=%v err=%v", ok, gerr))
							solved = ok
						}
						if solved {
							powRes <- tok
						} else {
							powRes <- ""
						}
					}()
				}
			}
			sharedCap := 40
			if os.Getenv("ARK_LOCAL_SOLVE") != "" {
				sharedCap = 4 // api.js 会话:solvePows 翻过 game 后等它自己打 gfct → SolveViaApiCheck
			}
			if os.Getenv("ARK_NO_POW") == "" && (!m.opts.ForceImageChallenge || os.Getenv("ARK_LOCAL_SOLVE") != "") && !gameSolved && gameAttempts < sharedCap && atomic.LoadInt32(&solving) == 0 && time.Since(lastGameAt) > 6*time.Second && (opts.Blob != "" || opts.YCKey != "") {
				if tok, _ := m.arkTok.Load().(string); tok != "" {
					gameAttempts++
					lastGameAt = time.Now()
					sess := strings.SplitN(tok, "|", 2)[0]
					// 记下这个 token 的完整串 —— 解完要发它,不是最新 roll 的
					sessFull := tok
					if opts.Blob != "" {
						m.vlog("pow take-over session=" + sess[:min(len(sess), 30)])
						atomic.AddInt32(&solving, 1)
						go func() {
							defer atomic.AddInt32(&solving, -1)
							solved := false
							act, perr := m.solveArkPows(ctx, sess)
							m.vlog(fmt.Sprintf("solvePows act=%s err=%v", act, perr))
							solved = act == "done"
							if (act == "challenge" || act == "game") && opts.YCKey != "" {
								// pows 翻成 game 后服务端已就绪 —— 之前 DENIED 是因为
								// pows 未过就打 gfct。现在直接打 api.js 的会话。
								ok, gerr := m.SolveArkGame(sessFull, opts.YCKey)
								m.vlog(fmt.Sprintf("solveGame done ok=%v err=%v", ok, gerr))
								solved = ok
							}
							if solved {
								powRes <- sessFull
							} else {
								powRes <- ""
							}
						}()
					} else {
						// 无 blob 的会话直接走 challenge 模式 —— /fc/gfct 拉图像题
						m.vlog("game take-over session=" + sess[:min(len(sess), 30)])
						go func() {
							ok, gerr := m.SolveArkGame(sessFull, opts.YCKey)
							m.vlog(fmt.Sprintf("solveGame done ok=%v err=%v", ok, gerr))
							if ok {
								powRes <- sessFull
							} else {
								powRes <- ""
							}
						}()
					}
					// 不关 VM —— api.js 在协议层解完后还要自己完结会话
					// (onCompleted/gt2 轮询),发它的 token 才算数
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
		case solvedSess := <-powRes:
			// 一次失败只是这一张 session 没解成 —— api.js 会继续 roll
			// 新 session,take-over 还能打;别急着 emit unsolved
			if solvedSess == "" {
				m.vlog("take-over failed — roll a fresh session")
				// 抽到下一张 session:api.js 卡在 bootstrap 不自己 roll,
				// forceReset + publicRunEnforcement 逼它发新 gt2
				m.loop.post(func() {
					_, _ = m.vm.RunString(`(function(){try{
						const api = globalThis[Object.keys(globalThis).find(function(k){return /^arkoseLabsClientApi/.test(k)})];
						if (api) {
							try { api.forceReset && api.forceReset(); } catch(_){}
							try { api.publicRunEnforcement && api.publicRunEnforcement(); } catch(_){}
						}
					}catch(_){}})()`)
				})
				continue
			}
			// solved:先等 api.js 完结会话(~25s),发它的 __arkToken
			graceEnd := time.Now().Add(25 * time.Second)
			for time.Now().Before(graceEnd) {
				if v := m.vm.Get("__arkToken"); v != nil && !goja.IsUndefined(v) && v.String() != "" {
					m.vlog("api.js completed token: " + v.String()[:min(len(v.String()), 70)])
					m.loop.close()
					return v.String(), nil
				}
				time.Sleep(600 * time.Millisecond)
			}
			// 发实际解开的那个 token(api.js 可能已 roll 到新 session)
			m.vlog("api.js no completion — emit solved session token")
			return solvedSess, nil
		case <-ctx.Done():
			m.loop.close()
			return "", ctx.Err()
		}
	}
}

func pkSlice(b []byte) string { return string(b) }

// ownGt2 用 api.js 的 c 指纹直接发 /fc/gt2 —— 独占 session,
// 服务端只见我们一条客户端轨迹,不被 api.js 的 pows/game 污染
func (m *sherlockMint) ownGt2(pk, site, blob, c string) (string, error) {
	vals := url.Values{
		"c":            {c},
		"public_key":   {pk},
		"site":         {site},
		"userbrowser":  {m.opts.UserAgent},
		"capi_version": {"4.6.1"},
		"capi_mode":    {"lightbox"},
		"style_theme":  {"default"},
		"language":     {"currentLanguage"},
		"rnd":          {fmt.Sprint(0.5 + float64(time.Now().UnixNano()%499999)/1000000)},
	}
	if blob != "" {
		vals.Set("data[blob]", blob)
		vals.Set("capi_mode", "inline") // susi deeplink 的 api.js 是 inline 模式
	}
	st, raw, err := m.arkReq(http.MethodPost,
		arkHost+"/fc/gt2/public_key/"+pk,
		map[string]string{
			"content-type": "application/x-www-form-urlencoded; charset=UTF-8",
			"origin":       arkHost,
			"referer":      "https://arks-client.adobe.com/",
		}, vals.Encode())
	if err != nil {
		return "", err
	}
	var j map[string]any
	if json.Unmarshal(raw, &j) != nil {
		return "", fmt.Errorf("gt2 %d: %.160s", st, raw)
	}
	tok, _ := j["token"].(string)
	if tok == "" {
		return "", fmt.Errorf("gt2 %d no token: %.160s", st, raw)
	}
	m.vlog(fmt.Sprintf("own gt2 %d sess=%.30s", st, tok))
	return tok, nil
}
