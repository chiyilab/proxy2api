// Package sentinel 在 goja 沙箱里跑 OpenAI 的哨兵 sdk.js，产出注册链路需要的
// sentinel PoW token（对标 Regert888/gpt-auto-register 的 sentinel_quickjs.py，
// 但执行引擎是纯 Go 的 goja，不依赖 Node）。
package sentinel

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/dop251/goja_nodejs/eventloop"
)

// SENTINEL_VERSION / URL 与上游对齐：OpenAI 侧更新的 sdk.js 用版本号隔离，
// 代码里的 patch 锚点针对该构建（换版本需重新校准）。
const (
	SENTINEL_VERSION   = "20260219f9f6"
	SENTINEL_SDK_URL   = "https://sentinel.openai.com/sentinel/" + SENTINEL_VERSION + "/sdk.js"
	SENTINEL_REQ_URL   = "https://sentinel.openai.com/backend-api/sentinel/req"
	SENTINEL_FRAME_URL = "https://sentinel.openai.com/backend-api/sentinel/frame.html?sv=" + SENTINEL_VERSION
)

// vmResult 是沙箱动作的输出通道载荷。
type vmResult struct {
	json string
	err  error
}

//go:embed env.js
var envScript string

//go:embed driver.js
var driverScript string

// 以下三处字符串替换把 sdk.js 内部对象暴露到沙箱全局，供 driver 在公开 API
// 失效时走 debug 兜底（与上游 openai_sentinel_quickjs.js 同构的 interop 手段）。
var sdkPatches = []struct{ anchor, replace string }{
	{"var SentinelSDK=", "globalThis.SentinelSDK="},
	// 保留原声明（后续代码还引用 P），在其后追加暴露。
	{"var P=new _;", "var P=new _;globalThis.__debugP=P;"},
	{
		"return o?r?.[n(63)]?ce({so:o,c:r[n(63)]},t):o:null},t.token=ye,t}({});",
		"return o?r?.[n(63)]?ce({so:o,c:r[n(63)]},t):o:null},t.token=ye,t.__debug_n=_n,t.__debug_bindProof=D,t}({});",
	},
}

// Env 是喂给 sdk.js 的浏览器/设备画像。所有字段必须与 HTTP 层指纹自洽
// （UA ↔ platform ↔ vendor ↔ 硬件），否则会被对端判为异常。
type Env struct {
	UserAgent           string
	Platform            string
	Vendor              string
	Language            string
	Languages           []string
	ScreenWidth         int
	ScreenHeight        int
	HardwareConcurrency int
	DeviceMemory        int // 0 表示不下发该键（仅 Chromium 有）
	MaxTouchPoints      int
	DevicePixelRatio    float64
	Timezone            string
}

// Opts 是一次 PoW 求解的入参。
type Opts struct {
	DeviceID string
	Flow     string // authorize_continue / username_password_create / oauth_create_account
	Env      Env

	// SDKFile 指定离线 sdk.js；为空时按 <tmp>/openai-sentinel-demo/<ver>/sdk.js 缓存，
	// 缓存不存在则在线下载（OpenAI 官方地址）。
	SDKFile string
	// Proxy 下载 sdk.js 用的代理（socks5/http）；留空直连。
	Proxy string

	// Req 发送 /sentinel/req：request_p 换 challenge。由 authflow 用指纹会话注入。
	Req func(requestP string) (map[string]any, error)

	// SB 可选：复用调用方持有的常驻沙箱（同一注册流程多次取 token 只加载一次 sdk.js）。
	// 为空时 Token 内部建临时沙箱，用完即关。
	SB *Sandbox

	Logf func(format string, args ...any)

	// BehaviorDurationMs 行为模拟时长（毫秒），solve 阶段播给 sdk 听。默认 4200。
	BehaviorDurationMs int
}

// Res 一次求解的输出。
type Res struct {
	Token   string // 主 sentinel token（请求头 openai-sentinel-token）
	SoToken string // SO token（请求头 openai-sentinel-so-token）；服务端未要求时为空
}

// Err 带分类的 PoW 错误。
type Err struct{ Kind, Message string }

func (e *Err) Error() string { return e.Kind + ": " + e.Message }

const (
	KindPow     = "pow"     // sdk 执行/结果问题
	KindNetwork = "network" // 下载/req 的网络问题
	KindConfig  = "config"  // 环境/缓存/文件问题
)

func errf(kind, format string, args ...any) error {
	return &Err{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

// Token 跑完整两段（requirements → /sentinel/req → solve），返回主 token 与 SO token。
func Token(ctx context.Context, o Opts) (*Res, error) {
	logf := o.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if strings.TrimSpace(o.DeviceID) == "" {
		return nil, errf(KindConfig, "缺少 device_id")
	}
	flow := o.Flow
	if flow == "" {
		flow = "authorize_continue"
	}
	if o.BehaviorDurationMs <= 0 {
		o.BehaviorDurationMs = 4200
	}

	envPayload, err := envToPayload(o.Env)
	if err != nil {
		return nil, err
	}
	envPayload["device_id"] = o.DeviceID

	// ── 沙箱：复用传入的或建临时的（requirements+solve 同 VM，sdk 状态连续，
	//    与真实浏览器里单页面单实例一致） ──
	sb := o.SB
	if sb == nil {
		sb, err = OpenSandbox(ctx, o.SDKFile, o.Proxy, o.Env, o.DeviceID, logf)
		if err != nil {
			return nil, err
		}
		defer sb.Close()
	}

	// ── 1) requirements ──
	reqOut, err := sb.Run(ctx, reqPayload(envPayload, flow, "requirements"), 20*time.Second)
	if err != nil {
		return nil, err
	}
	if msg := toStr(reqOut["error"]); msg != "" {
		return nil, errf(KindPow, "requirements 失败: %s", msg)
	}
	requestP := strings.TrimSpace(toStr(reqOut["request_p"]))
	if requestP == "" {
		return nil, errf(KindPow, "requirements 未返回 request_p")
	}
	logf("sentinel: request_p len=%d", len(requestP))

	// ── 2) /sentinel/req 换 challenge ──
	if o.Req == nil {
		return nil, errf(KindConfig, "缺少 Req（/sentinel/req 调用方未注入）")
	}
	challenge, err := o.Req(requestP)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(toStr(challenge["token"])) == "" {
		return nil, errf(KindPow, "challenge token 为空")
	}

	// ── 3) solve ──
	solvePayload := reqPayload(envPayload, flow, "solve")
	solvePayload["request_p"] = requestP
	solvePayload["challenge"] = challenge
	solvePayload["behavior_duration_ms"] = o.BehaviorDurationMs
	solveOut, err := sb.Run(ctx, solvePayload, 35*time.Second)
	if err != nil {
		return nil, err
	}
	if msg := toStr(solveOut["error"]); msg != "" {
		return nil, errf(KindPow, "solve 失败: %s", msg)
	}

	sdkToken := strings.TrimSpace(toStr(solveOut["token"]))
	soRaw := strings.TrimSpace(toStr(solveOut["so_token"]))
	if sdkToken == "" {
		// debug 兜底路径返回的是 final_p/t，不是主 token —— 按失败处理，
		// 避免把风控特征明显的伪 token 发出去。
		return nil, errf(KindPow, "SDK 主 token 为空，中止（避免把伪 token 发给服务端）")
	}
	soRequired := false
	if so, ok := challenge["so"].(map[string]any); ok {
		if req, ok := so["required"].(bool); ok && req {
			soRequired = true
		}
	}
	if soRequired && soRaw == "" {
		return nil, errf(KindPow, "服务端要求 SO token 但求解为空，中止")
	}
	logf("sentinel: OK token len=%d so=%s", len(sdkToken), map[bool]string{true: "Y", false: "N/A(未要求)"}[soRequired])
	return &Res{Token: sdkToken, SoToken: soRaw}, nil
}

// ReqPayload 构造 /sentinel/req 的请求体（authflow 注入会话时用）。
func ReqPayload(deviceID, flow, requestP string) map[string]any {
	return map[string]any{"p": requestP, "id": deviceID, "flow": flow}
}

// ReqHeaders 返回 /sentinel/req 需要的请求头。
func ReqHeaders() map[string]string {
	return map[string]string{
		"origin":          "https://sentinel.openai.com",
		"referer":         SENTINEL_FRAME_URL,
		"content-type":    "text/plain;charset=UTF-8",
		"accept":          "*/*",
		"sec-fetch-dest":  "empty",
		"sec-fetch-mode":  "cors",
		"sec-fetch-site":  "same-origin",
		"accept-language": "en-US,en;q=0.9",
	}
}

func toStr(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
		return fmt.Sprintf("%v", v)
	}
}

func envToPayload(e Env) (map[string]any, error) {
	ua := strings.TrimSpace(e.UserAgent)
	if ua == "" {
		ua = defaultUA
	}
	lang := e.Language
	if lang == "" {
		lang = "en-US"
	}
	languages := e.Languages
	if len(languages) == 0 {
		languages = []string{lang, "en"}
	}
	platform := e.Platform
	if platform == "" {
		switch {
		case strings.Contains(strings.ToLower(ua), "iphone"):
			platform = "iPhone"
		case strings.Contains(strings.ToLower(ua), "mac"):
			platform = "MacIntel"
		default:
			platform = "Win32"
		}
	}
	vendor := e.Vendor
	if vendor == "" {
		if strings.Contains(strings.ToLower(ua), "firefox") {
			vendor = ""
		} else {
			vendor = "Google Inc."
		}
	}
	tz := e.Timezone
	if tz == "" {
		tz = "UTC"
	}
	sw, sh := e.ScreenWidth, e.ScreenHeight
	if sw <= 0 {
		sw = 1920
	}
	if sh <= 0 {
		sh = 1080
	}
	hw := e.HardwareConcurrency
	if hw <= 0 {
		hw = 8
	}
	dpr := e.DevicePixelRatio
	if dpr <= 0 {
		dpr = 1
	}
	payload := map[string]any{
		"user_agent":           ua,
		"screen_width":         sw,
		"screen_height":        sh,
		"language":             lang,
		"languages":            languages,
		"platform":             platform,
		"vendor":               vendor,
		"hardware_concurrency": hw,
		"browser_type":         "",
		"device_pixel_ratio":   dpr,
		"max_touch_points":     e.MaxTouchPoints,
		"timezone":             tz,
	}
	if e.DeviceMemory > 0 {
		payload["device_memory"] = e.DeviceMemory
	}
	return payload, nil
}

// ensureSDKFile 优先显式路径，其次临时目录缓存，最后在线下载。
func ensureSDKFile(ctx context.Context, explicit, proxy string, logf func(string, ...any)) (string, error) {
	candidates := []string{explicit}
	if envPath := strings.TrimSpace(os.Getenv("OPENAI_SENTINEL_SDK_FILE")); envPath != "" && explicit == "" {
		candidates = append(candidates, envPath)
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		st, err := os.Stat(c)
		if err != nil {
			return "", errf(KindConfig, "sdk.js 路径不可用 %s: %v", c, err)
		}
		if st.Size() == 0 {
			return "", errf(KindConfig, "sdk.js 为空文件: %s", c)
		}
		return c, nil
	}
	cacheDir := filepath.Join(os.TempDir(), "openai-sentinel-demo", SENTINEL_VERSION)
	cacheFile := filepath.Join(cacheDir, "sdk.js")
	if st, err := os.Stat(cacheFile); err == nil && st.Size() > 0 {
		return cacheFile, nil
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", errf(KindConfig, "创建缓存目录失败: %v", err)
	}
	logf("sentinel: 下载 sdk.js %s", SENTINEL_SDK_URL)
	data, err := downloadSDK(ctx, SENTINEL_SDK_URL, proxy)
	if err != nil {
		return "", errf(KindNetwork, "下载 sdk.js 失败: %v", err)
	}
	if len(data) == 0 {
		return "", errf(KindNetwork, "下载 sdk.js 响应为空")
	}
	if err := os.WriteFile(cacheFile, data, 0o644); err != nil {
		return "", errf(KindConfig, "写 sdk.js 缓存失败: %v", err)
	}
	return cacheFile, nil
}

func downloadSDK(ctx context.Context, url, proxy string) ([]byte, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	transport := &http.Transport{}
	if strings.TrimSpace(proxy) != "" {
		pu, err := normalizeProxyURL(proxy)
		if err == nil {
			transport.Proxy = http.ProxyURL(pu)
		}
	}
	client.Transport = transport
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("accept", "*/*")
	req.Header.Set("accept-language", "en-US,en;q=0.9")
	req.Header.Set("referer", "https://auth.openai.com/")
	req.Header.Set("sec-fetch-dest", "script")
	req.Header.Set("sec-fetch-mode", "no-cors")
	req.Header.Set("sec-fetch-site", "same-site")
	req.Header.Set("user-agent", defaultUA)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

// reqPayload 构造一个 action 的完整 payload（env 字段 + action/flow）。
func reqPayload(envPayload map[string]any, flow, action string) map[string]any {
	p := map[string]any{"action": action, "flow": flow}
	for k, v := range envPayload {
		p[k] = v
	}
	return p
}

// ── 常驻沙箱 ──
//
// Sandbox 起一个常驻 goja eventloop：env.js + sdk.js 只加载执行一次，
// 之后每次 Run 只重跑 driver.js（IIFE 可重入），state 与真实浏览器单页面一致。
// 生命周期与一次注册（一个 Flow/一个账号）对齐——不跨账号复用，避免指纹关联。

var sdkSrcCache sync.Map // sdk.js 路径 -> 已 patch 的源码字符串（进程级缓存）

type Sandbox struct {
	loop   *eventloop.EventLoop
	resCh  chan vmResult
	mu     sync.Mutex // Run 串行化
	runSeq int64
	closed bool
}

// sdkSource 读 sdk.js 并打 patch，结果进程级缓存（同一路径不重复读盘+替换）。
func sdkSource(path string, logf func(string, ...any)) (string, error) {
	if v, ok := sdkSrcCache.Load(path); ok {
		return v.(string), nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", errf(KindConfig, "读 sdk.js 失败: %v", err)
	}
	sdk := string(raw)
	for _, p := range sdkPatches {
		if strings.Contains(sdk, p.anchor) {
			sdk = strings.Replace(sdk, p.anchor, p.replace, 1)
		} else {
			logf("sentinel: patch 锚点未命中(可接受, 走公开 API): %.40q", p.anchor)
		}
	}
	sdkSrcCache.Store(path, sdk)
	return sdk, nil
}

// OpenSandbox 解析 sdk 文件（缓存/下载）并建一个常驻沙箱。
// env/deviceID 即 __input 的初始内容（env.js 启动时读指纹字段）。
func OpenSandbox(ctx context.Context, sdkFile, proxy string, env Env, deviceID string, logf func(string, ...any)) (*Sandbox, error) {
	sdkPath, err := ensureSDKFile(ctx, sdkFile, proxy, logf)
	if err != nil {
		return nil, err
	}
	envPayload, err := envToPayload(env)
	if err != nil {
		return nil, err
	}
	envPayload["device_id"] = deviceID
	return NewSandbox(sdkPath, reqPayload(envPayload, "", "requirements"), logf)
}

// NewSandbox 用指定 sdk.js 路径建常驻沙箱。initPayload 为 env.js 的初始输入。
func NewSandbox(sdkPath string, initPayload map[string]any, logf func(string, ...any)) (*Sandbox, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	sdk, err := sdkSource(sdkPath, logf)
	if err != nil {
		return nil, err
	}
	inJSON, err := json.Marshal(initPayload)
	if err != nil {
		return nil, errf(KindConfig, "编码 init payload 失败: %v", err)
	}

	sb := &Sandbox{}
	loop := eventloop.NewEventLoop(eventloop.EnableConsole(false))
	loop.Start()

	initErr := make(chan error, 1)
	loop.RunOnLoop(func(vm *goja.Runtime) {
		defer func() {
			if r := recover(); r != nil {
				initErr <- fmt.Errorf("sandbox init panic: %v", r)
			}
		}()
		registerHostFuncs(vm, sb)
		_ = vm.Set("__input", string(inJSON))
		if _, err := vm.RunScript("env.js", envScript); err != nil {
			initErr <- fmt.Errorf("env.js 失败: %v", err)
			return
		}
		if _, err := vm.RunScript("sdk.js", sdk); err != nil {
			initErr <- fmt.Errorf("sdk.js 加载失败: %v", err)
			return
		}
		initErr <- nil
	})
	if err := <-initErr; err != nil {
		loop.Stop()
		return nil, errf(KindPow, "%v", err)
	}
	sb.loop = loop
	logf("sentinel: 常驻沙箱就绪 (%s)", filepath.Base(sdkPath))
	return sb, nil
}

// Run 在常驻 VM 里跑一次 driver action。结果带 run_id 标签过滤陈旧输出。
func (sb *Sandbox) Run(ctx context.Context, payload map[string]any, timeout time.Duration) (map[string]any, error) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.closed {
		return nil, errf(KindConfig, "sandbox 已关闭")
	}
	sb.runSeq++
	payload["run_id"] = sb.runSeq
	inJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, errf(KindConfig, "编码 action payload 失败: %v", err)
	}
	sb.resCh = make(chan vmResult, 1)

	runErr := make(chan error, 1)
	sb.loop.RunOnLoop(func(vm *goja.Runtime) {
		defer func() {
			if r := recover(); r != nil {
				runErr <- fmt.Errorf("driver panic: %v", r)
			}
		}()
		_ = vm.Set("__input", string(inJSON))
		if _, err := vm.RunScript("driver.js", driverScript); err != nil {
			runErr <- fmt.Errorf("driver.js 失败: %v", err)
			return
		}
		runErr <- nil
	})
	if err := <-runErr; err != nil {
		return nil, errf(KindPow, "%v", err)
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, errf(KindNetwork, "sentinel 取消: %v", ctx.Err())
		case r := <-sb.resCh:
			if r.err != nil {
				return nil, errf(KindPow, "%v", r.err)
			}
			var out map[string]any
			if err := json.Unmarshal([]byte(r.json), &out); err != nil {
				return nil, errf(KindPow, "action 输出不是 JSON: %v", err)
			}
			// 陈旧 run 的晚到结果（run_id 不匹配）丢弃，继续等当前 run
			if rid, ok := out["run_id"]; ok && fmt.Sprint(rid) != fmt.Sprint(sb.runSeq) {
				continue
			}
			delete(out, "run_id")
			return out, nil
		case <-timer.C:
			return nil, errf(KindPow, "action 超时(%s)", timeout)
		}
	}
}

// Close 停止事件循环。
func (sb *Sandbox) Close() {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.closed || sb.loop == nil {
		return
	}
	sb.closed = true
	done := make(chan struct{})
	go func() { sb.loop.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		sb.loop.StopNoWait()
	}
}

// registerHostFuncs 注册 Go 原生能力（随机数/时钟/WebCrypto digest/base64 等）。
// __goFinish 把 driver 的输出推到 sb.resCh（当前 Run 的通道）。
func registerHostFuncs(vm *goja.Runtime, sb *Sandbox) {
	_ = vm.Set("__goRandomBytes", func(call goja.FunctionCall) goja.Value {
		n := call.Argument(0).ToInteger()
		if n < 0 || n > 1<<16 {
			panic(vm.NewTypeError("字节数超限"))
		}
		buf := make([]byte, n)
		if _, err := rand.Read(buf); err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(buf)
	})
	_ = vm.Set("__goNowMs", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(float64(time.Now().UnixMilli()))
	})
	_ = vm.Set("__goRandomUUID", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(uuidV4())
	})
	_ = vm.Set("__goDigest", func(call goja.FunctionCall) goja.Value {
		algo := normalizeAlgo(call.Argument(0).String())
		data, err := goBytes(vm, call.Argument(1))
		if err != nil {
			return rejectedPromise(vm, "digest 输入错误: "+err.Error())
		}
		outBytes, err := digest(algo, data)
		if err != nil {
			return rejectedPromise(vm, err.Error())
		}
		return resolvedPromise(vm, outBytes)
	})
	_ = vm.Set("__goBytesToB64", func(call goja.FunctionCall) goja.Value {
		b, err := goBytes(vm, call.Argument(0))
		if err != nil {
			panic(vm.NewTypeError(err.Error()))
		}
		return vm.ToValue(base64.StdEncoding.EncodeToString(b))
	})
	_ = vm.Set("__goB64ToBytes", func(call goja.FunctionCall) goja.Value {
		s := strings.TrimSpace(call.Argument(0).String())
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			panic(vm.NewTypeError("atob: 非法 base64"))
		}
		return vm.ToValue(b)
	})
	_ = vm.Set("__goFinish", func(call goja.FunctionCall) goja.Value {
		out := call.Argument(0).String()
		if ch := sb.resCh; ch != nil {
			select {
			case ch <- vmResult{json: out}:
			default:
			}
		}
		return goja.Undefined()
	})
}

// ---- 底层工具 ----

func uuidV4() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	const hexDigits = "0123456789abcdef"
	out := make([]byte, 0, 36)
	for i, x := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out = append(out, '-')
		}
		out = append(out, hexDigits[x>>4], hexDigits[x&0x0f])
	}
	return string(out)
}

func normalizeAlgo(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "SHA-"), "SHA")
	switch s {
	case "1":
		return "SHA-1"
	case "256", "384", "512":
		return "SHA-" + s
	}
	return s
}

func digest(algo string, data []byte) ([]byte, error) {
	switch algo {
	case "SHA-1":
		h := sha1.Sum(data)
		return h[:], nil
	case "SHA-256":
		h := sha256.Sum256(data)
		return h[:], nil
	case "SHA-384":
		h := sha512.Sum384(data)
		return h[:], nil
	case "SHA-512":
		h := sha512.Sum512(data)
		return h[:], nil
	case "MD5":
		h := md5.Sum(data)
		return h[:], nil
	default:
		return nil, fmt.Errorf("不支持的 digest 算法: %s", algo)
	}
}

// goBytes 把 JS 传来的 Uint8Array/ArrayBuffer 导出为 Go []byte。
func goBytes(vm *goja.Runtime, v goja.Value) ([]byte, error) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil, fmt.Errorf("空输入")
	}
	if ab, ok := v.Export().(goja.ArrayBuffer); ok {
		return ab.Bytes(), nil
	}
	obj := v.ToObject(vm)
	bufV := obj.Get("buffer")
	if bufV != nil && !goja.IsUndefined(bufV) && !goja.IsNull(bufV) {
		if ab, ok := bufV.Export().(goja.ArrayBuffer); ok {
			off := obj.Get("byteOffset").ToInteger()
			ln := obj.Get("byteLength").ToInteger()
			b := ab.Bytes()
			if off >= 0 && ln >= 0 && int(off+ln) <= len(b) {
				return b[off : off+ln], nil
			}
		}
	}
	if arr, ok := v.Export().([]interface{}); ok {
		out := make([]byte, len(arr))
		for i, x := range arr {
			f, _ := x.(float64)
			out[i] = byte(int(f) & 0xff)
		}
		return out, nil
	}
	return nil, fmt.Errorf("无法识别的字节输入类型 %T", v.Export())
}

func resolvedPromise(vm *goja.Runtime, val interface{}) goja.Value {
	scr, err := vm.RunScript("mkres.js", `(function(v){ return Promise.resolve(v); })`)
	if err != nil {
		panic(err)
	}
	fn, _ := goja.AssertFunction(scr)
	ret, err := fn(goja.Undefined(), vm.ToValue(val))
	if err != nil {
		panic(err)
	}
	return ret
}

func rejectedPromise(vm *goja.Runtime, msg string) goja.Value {
	scr, err := vm.RunScript("mkrej.js", `(function(m){ return Promise.reject(new Error(m)); })`)
	if err != nil {
		panic(err)
	}
	fn, _ := goja.AssertFunction(scr)
	ret, err := fn(goja.Undefined(), vm.ToValue(msg))
	if err != nil {
		panic(err)
	}
	return ret
}

func normalizeProxyURL(proxy string) (*url.URL, error) {
	// SOCKS5 建议用 socks5h（DNS 走代理端解析），Go 的 socks5 代理天然远端解析
	raw := strings.TrimSpace(proxy)
	if strings.HasPrefix(raw, "socks5://") && !strings.HasPrefix(raw, "socks5h://") {
		raw = "socks5h://" + raw[len("socks5://"):]
	}
	return url.Parse(raw)
}

const defaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36"
