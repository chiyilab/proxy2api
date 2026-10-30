package authflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/cyi-cc/proxy2api/backend/internal/gptreg/pkg/codeprovider"
	"github.com/cyi-cc/proxy2api/backend/internal/gptreg/pkg/sentinel"
)

// Config 单次注册的运行时配置。
type Config struct {
	Proxy   string // socks5/http 代理，空=直连
	Timeout time.Duration
	// AllowLogin=1：authorize/continue 把邮箱判为"已有账号"时走 OTP 登录拿凭证，
	// 否则 fast-fail（KindEmailRegistered）。
	AllowLogin bool
	// PhoneNumber：触发 add-phone 风控时用它收短信验证码；空则 fast-fail。
	PhoneNumber string
	Timezone    string // IANA；空则按出口 IP 国家推断
	HTTPTrace   bool
	Log         func(format string, args ...any)
	SDKFile     string // 离线 sentinel sdk.js 路径
}

func (c Config) logf(format string, args ...any) {
	if c.Log != nil {
		c.Log(format, args...)
	}
}

func (c Config) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 60 * time.Second
}

// Flow 是 auth.openai.com 注册状态机（对标上游 AuthFlow）。
type Flow struct {
	cfg     Config
	sess    *Session
	profile ChromeProfile
	result  Result

	// 运行时状态
	csrfToken    string
	deviceID     string
	accountID    string // chatgpt-account-id（wham/accounts/check 的 default_account_id）
	isExisting   bool
	existingMode string
	pageType     string

	// password/add 返回的 continue_url——password/add 会作废旧 at（token_revoked），
	// session cookie 续不上时用它回跳换全新会话兜底。
	passwordContinueURL string

	lastSentinelToken string
	lastSentinelSo    string
	sb                *sentinel.Sandbox // 常驻 PoW 沙箱（sdk.js 整个注册只加载一次）

	authURL string
}

// New 构造流程。
func New(cfg Config) *Flow {
	profile := DefaultProfile(cfg.Timezone)
	if cfg.Log == nil {
		cfg.Log = func(string, ...any) {}
	}
	return &Flow{cfg: cfg, profile: profile}
}

// Result 暴露当前结果（异常中断后也可取部分凭证）。
func (f *Flow) Result() Result { return f.result }

// ── 底层便捷 ──

func (f *Flow) logf(format string, args ...any) { f.cfg.logf(format, args...) }

func (f *Flow) commonHeaders(referer string) map[string]string {
	return f.profile.commonHeaders(referer, f.deviceID, datadogTrace())
}

func (f *Flow) navHeaders() map[string]string { return f.profile.navigationHeaders() }

func (f *Flow) withSentinel(h map[string]string) map[string]string {
	out := copyHeaders(h)
	if f.lastSentinelToken != "" {
		out["openai-sentinel-token"] = f.lastSentinelToken
	}
	if f.lastSentinelSo != "" {
		out["openai-sentinel-so-token"] = f.lastSentinelSo
	}
	return out
}

func (f *Flow) trace(step string, resp *Resp) {
	if !f.cfg.HTTPTrace {
		return
	}
	f.logf("[http] %s -> %d req=%s ct=%s body=%s",
		step, resp.StatusCode, resp.RequestID(), resp.ContentType(), truncate(resp.Text(), 200))
}

// doRequest 发请求；非 2xx 返回 *FlowError（带 body 摘要）。
func (f *Flow) doRequest(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (*Resp, error) {
	resp, err := f.sess.Do(ctx, method, rawURL, headers, body)
	if err != nil {
		return nil, wrapErr(KindNetwork, err)
	}
	return resp, nil
}

func (f *Flow) doJSON(ctx context.Context, step, method, rawURL, referer string, payload any, extra map[string]string) (map[string]any, *Resp, error) {
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
		if err != nil {
			return nil, nil, flowErr(KindUnexpected, "编码 JSON 失败: %v", err)
		}
	}
	h := f.commonHeaders(referer)
	h["Content-Type"] = "application/json"
	for k, v := range extra {
		if v != "" {
			h[k] = v
		}
	}
	resp, err := f.doRequest(ctx, method, rawURL, h, body)
	if err != nil {
		return nil, resp, err
	}
	f.trace(step, resp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp, flowErrf(resp, KindUnexpected, "%s 失败", step)
	}
	data, err := jsonMap(resp.Body)
	if err != nil {
		return nil, resp, flowErr(KindUnexpected, "%s 响应非 JSON: %v", step, err)
	}
	return data, resp, nil
}

// sentinelEnv 当前 profile 的指纹画像（与 HTTP 层自洽）。
func (f *Flow) sentinelEnv() sentinel.Env {
	return sentinel.Env{
		UserAgent:           f.profile.UserAgent,
		Platform:            f.profile.Platform,
		Vendor:              f.profile.Vendor,
		Language:            f.profile.Language,
		Languages:           []string{f.profile.Language, "en"},
		ScreenWidth:         f.profile.ScreenW,
		ScreenHeight:        f.profile.ScreenH,
		HardwareConcurrency: f.profile.HardwareConcurrency,
		DeviceMemory:        f.profile.DeviceMemory,
		MaxTouchPoints:      f.profile.MaxTouchPoints,
		DevicePixelRatio:    f.profile.DevicePixelRatio,
		Timezone:            f.profile.Timezone,
	}
}

// ensureSandbox 懒建常驻沙箱（一次注册一个，sdk.js 只加载一次）。
func (f *Flow) ensureSandbox(ctx context.Context) (*sentinel.Sandbox, error) {
	if f.sb != nil {
		return f.sb, nil
	}
	sb, err := sentinel.OpenSandbox(ctx, f.cfg.SDKFile, f.cfg.Proxy, f.sentinelEnv(), f.deviceID, f.cfg.Log)
	if err != nil {
		return nil, err
	}
	f.sb = sb
	return sb, nil
}

// closeSandbox 注册结束释放沙箱。
func (f *Flow) closeSandbox() {
	if f.sb != nil {
		f.sb.Close()
		f.sb = nil
	}
}

// runSentinel 跑一段 PoW，刷新实例上的 token/so。
func (f *Flow) runSentinel(ctx context.Context, flow string) (string, string, error) {
	req := func(requestP string) (map[string]any, error) {
		payload := sentinel.ReqPayload(f.deviceID, flow, requestP)
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		h := sentinel.ReqHeaders()
		h["User-Agent"] = f.profile.UserAgent
		h["Accept-Language"] = f.profile.LangFull
		mergeDatadog(h, datadogTrace())
		resp, err := f.sess.Do(ctx, "POST", sentinel.SENTINEL_REQ_URL, h, data)
		if err != nil {
			return nil, err
		}
		f.trace("sentinel_req", resp)
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("/sentinel/req HTTP %d: %s", resp.StatusCode, truncate(resp.Text(), 200))
		}
		return jsonMap(resp.Body)
	}
	sb, err := f.ensureSandbox(ctx)
	if err != nil {
		return "", "", wrapErr(KindPoW, err)
	}
	res, err := sentinel.Token(ctx, sentinel.Opts{
		DeviceID: f.deviceID,
		Flow:     flow,
		Env:      f.sentinelEnv(),
		Req:      req,
		SB:       sb,
		Logf:     f.cfg.Log,
	})
	if err != nil {
		return "", "", wrapErr(KindPoW, err)
	}
	f.lastSentinelToken = res.Token
	if res.SoToken != "" {
		f.lastSentinelSo = res.SoToken
	}
	return res.Token, res.SoToken, nil
}

// ── 各步 ──

// checkProxyAndLoc 探测出口（可选步骤，失败不阻断）。
func (f *Flow) checkProxyAndLoc(ctx context.Context) {
	resp, err := f.sess.Get(ctx, "https://cloudflare.com/cdn-cgi/trace", map[string]string{
		"User-Agent": f.profile.UserAgent,
	})
	if err != nil || resp.StatusCode != 200 {
		f.logf("网络预检查不可用: %v", err)
		return
	}
	trace := resp.Text()
	ip := regexp.MustCompile(`(?m)^ip=([^\n]+)`).FindStringSubmatch(trace)
	loc := regexp.MustCompile(`(?m)^loc=([^\n]+)`).FindStringSubmatch(trace)
	ipStr, locStr := "N/A", ""
	if len(ip) > 1 {
		ipStr = ip[1]
	}
	if len(loc) > 1 {
		locStr = loc[1]
	}
	f.logf("网络正常 - IP: %s 地区: %s", ipStr, locStr)
	if locStr != "" && f.cfg.Timezone == "" {
		if tz := CountryTimezone(locStr); tz != "" {
			f.profile.Timezone = tz
		}
	}
}

// warmup 在 chatgpt.com 种 oai-did cookie（最多 4 次，判据= cookie 落地）。
func (f *Flow) warmup(ctx context.Context) error {
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(3+attempt*2) * time.Second)
			f.renewSession()
		}
		headers := f.navHeaders()
		finalURL, resp, err := f.sess.FollowNavigation(ctx, "https://chatgpt.com", headers, 8)
		_ = finalURL
		if err != nil {
			f.logf("warmup 第 %d/4 次失败: %v", attempt+1, err)
			continue
		}
		f.trace(fmt.Sprintf("warmup_%d", attempt+1), resp)
		if f.sess.hasCookie("oai-did") {
			f.logf("warmup 完成（第 %d 次，oai-did 已种）", attempt+1)
			// 关键：warmup 已种 oai-did，立刻用它作为 deviceID。
			// 否则 getAuthURL 会新生成 UUID 当 ext-oai-did，而服务端从 cookie 读到的
			// device_id 是另一个值 → 三者不一致，验码 401（HAR 实测三者相同）。
			if did := f.sess.cookie("oai-did"); did != "" {
				f.deviceID = did
				f.logf("deviceID 取自 oai-did: %s", did)
			}
			return nil
		}
		f.logf("warmup 第 %d/4 次未种到 oai-did (http %d)", attempt+1, resp.StatusCode)
	}
	return flowErr(KindWarmup, "warmup 失败：4 次重试均未拿到 chatgpt.com 的 oai-did cookie（多为出口被 CF 拦或网络不通）")
}

func (f *Flow) renewSession() {
	if f.sess != nil {
		f.sess.close()
	}
	sess, err := NewSession(f.cfg.Proxy)
	if err != nil {
		f.logf("重建会话失败: %v", err)
		return
	}
	f.sess = sess
}

func (f *Flow) getCSRF(ctx context.Context) error {
	f.logf("[1/10] 获取 CSRF Token...")
	var last *Resp
	for attempt := 0; attempt < 3; attempt++ {
		h := f.commonHeaders("https://chatgpt.com/auth/login")
		resp, err := f.doRequest(ctx, "GET", "https://chatgpt.com/api/auth/csrf", h, nil)
		if err != nil {
			return err
		}
		f.trace("chatgpt_csrf", resp)
		if resp.StatusCode == 403 && attempt < 2 {
			time.Sleep(time.Duration(attempt+1) * 5 * time.Second)
			continue
		}
		if resp.StatusCode != 200 {
			return flowErrf(resp, KindBlocked, "CSRF 接口返回 %d", resp.StatusCode)
		}
		data, err := jsonMap(resp.Body)
		if err != nil {
			return flowErr(KindUnexpected, "CSRF 响应非 JSON")
		}
		f.csrfToken = str(data, "csrfToken")
		if f.csrfToken == "" {
			return flowErr(KindUnexpected, "CSRF Token 为空")
		}
		return nil
	}
	_ = last
	return flowErr(KindBlocked, "CSRF 接口连续被 CF 403")
}

func (f *Flow) getAuthURL(ctx context.Context, email string) error {
	f.logf("[2/10] 获取 OpenAI 授权地址...")
	if f.deviceID == "" {
		f.deviceID = newUUID()
	}
	// 严格对齐浏览器 HAR：不带 ext-passkey-client-capabilities
	//（带上会被服务端判为支持 passkey → 走 passkey 引导，不发邮箱验证码，
	//  实测导致 authorize 之后邮箱收不到码）
	q := map[string]string{
		"prompt":                  "login",
		"screen_hint":             "login_or_signup",
		"ext-oai-did":             f.deviceID,
		"auth_session_logging_id": newUUID(),
	}
	if email != "" {
		q["login_hint"] = email
	}
	u := "https://chatgpt.com/api/auth/signin/openai?" + urlEncodeForm(q)
	referer := "https://chatgpt.com/auth/login"
	if email != "" {
		referer = "https://chatgpt.com/auth/login_with?callback_path=%2F&screen_hint=login_or_signup&login_hint=" + urlEncodeForm(map[string]string{"e": email})[2:]
	}
	h := f.commonHeaders(referer)
	h["Content-Type"] = "application/x-www-form-urlencoded"
	body := urlEncodeForm(map[string]string{
		"csrfToken":   f.csrfToken,
		"callbackUrl": "https://chatgpt.com/",
		"json":        "true",
	})
	resp, err := f.doRequest(ctx, "POST", u, h, []byte(body))
	if err != nil {
		return err
	}
	f.trace("chatgpt_signin_openai", resp)
	if resp.StatusCode != 200 {
		return flowErrf(resp, KindInvalidState, "signin/openai 失败")
	}
	data, err := jsonMap(resp.Body)
	if err != nil {
		return flowErr(KindUnexpected, "signin/openai 响应非 JSON")
	}
	f.authURL = str(data, "url")
	if f.authURL == "" {
		return flowErr(KindInvalidState, "signin/openai 未返回 auth url")
	}
	f.logf("授权地址: %s", f.authURL) // 对照 HAR authorize 参数
	return nil
}

func (f *Flow) authOAuthInit(ctx context.Context) error {
	f.logf("[3/10] OAuth 初始化...")
	h := f.navHeaders()
	h["Referer"] = "https://chatgpt.com/"
	h["Sec-Fetch-Site"] = "cross-site"
	delete(h, "Sec-Fetch-User")
	finalURL, resp, err := f.sess.FollowNavigation(ctx, f.authURL, h, 12)
	if err != nil {
		return wrapErr(KindNetwork, err)
	}
	f.trace("auth_oauth_init", resp)
	f.logf("authorize 链最终: %s", truncateURL(finalURL))

	if did := f.sess.cookie("oai-did"); did != "" {
		f.deviceID = did
	} else {
		m := regexp.MustCompile(`oai-did["\s:=]+([a-f0-9-]{36})`).FindSubmatch(resp.Body)
		if len(m) > 1 {
			f.deviceID = string(m[1])
		} else {
			f.deviceID = newUUID()
			f.logf("未从响应取到 device_id，使用生成值")
		}
	}
	f.result.DeviceID = f.deviceID
	return nil
}

// authorizeContinue 提交邮箱并解析 page.type（signup vs 已有账号）。
func (f *Flow) authorizeContinue(ctx context.Context, email, token string, screenHint, referer string) (map[string]any, error) {
	headers := f.commonHeaders(referer)
	headers["Content-Type"] = "application/json"
	if token != "" {
		headers["openai-sentinel-token"] = token
	}
	if f.lastSentinelSo != "" {
		headers["openai-sentinel-so-token"] = f.lastSentinelSo
	}
	payload := map[string]any{
		"username":    map[string]any{"value": email, "kind": "email"},
		"screen_hint": screenHint,
	}
	body, _ := json.Marshal(payload)
	resp, err := f.doRequest(ctx, "POST", "https://auth.openai.com/api/accounts/authorize/continue", headers, body)
	if err != nil {
		return nil, err
	}
	f.trace("authorize_continue_"+screenHint, resp)
	if resp.StatusCode != 200 {
		if resp.StatusCode == 429 {
			return nil, flowErrf(resp, KindRateLimited, "authorize/continue 被限流(screen_hint=%s) req=%s", screenHint, resp.RequestID())
		}
		return nil, flowErrf(resp, KindInvalidState,
			"authorize/continue 失败(screen_hint=%s) req=%s", screenHint, resp.RequestID())
	}
	data, err := jsonMap(resp.Body)
	if err != nil {
		return nil, flowErr(KindUnexpected, "authorize/continue 响应非 JSON")
	}
	return data, nil
}

// signup 判定并返回 isNew（True=新注册流程）。
func (f *Flow) signup(ctx context.Context, email, token string) (bool, error) {
	f.logf("[5/10] 提交注册邮箱...")
	data, err := f.authorizeContinue(ctx, email, token, "signup", "https://auth.openai.com/create-account")
	if err != nil {
		return false, err
	}
	pt := strings.ToLower(pageTypeOf(data))
	cu := strings.ToLower(continueURLOf(data))
	f.pageType = pt
	switch {
	case pt == "create_account_password" || strings.Contains(cu, "/create-account/password"):
		f.isExisting = false
		f.existingMode = ""
		f.logf("注册邮箱已提交（新账号，create-account/password）")
		return true, nil
	case pt == "email_otp_verification":
		mode := str(pagePayloadOf(data), "email_verification_mode")
		f.existingMode = mode
		if mode == "passwordless_signup" {
			f.isExisting = false
			f.logf("服务端选择 passwordless 注册（新账号，无密码）")
		} else {
			f.isExisting = true
			f.logf("检测到已有账号，走 OTP 登录流程 (mode=%s)", mode)
		}
		return !f.isExisting, nil
	default:
		f.isExisting = true
		f.existingMode = str(pagePayloadOf(data), "email_verification_mode")
		f.logf("非标准返回 page_type=%s continue_url=%s，按已有账号处理", pt, cu)
		return false, nil
	}
}

// registerPassword 新号设密码。
func (f *Flow) registerPassword(ctx context.Context, email string) (bool, error) {
	f.logf("[5.5/10] 注册密码...")
	password := randomPassword()

	// 先访问 create-account/password 页面（建立服务端状态）
	if resp, err := f.doRequest(ctx, "GET", "https://auth.openai.com/create-account/password",
		f.commonHeaders("https://auth.openai.com/create-account"), nil); err == nil {
		f.logf("create-account/password 页面: %d", resp.StatusCode)
	}

	// 注册前刷新 sentinel（flow=username_password_create；该 flow 服务端不下发 so 块，
	// 返回空 so 时不覆盖实例上的 so，避免后续 email-otp 请求丢掉 SO 头）
	soForRequest := f.lastSentinelSo
	if _, so, err := f.runSentinel(ctx, "username_password_create"); err == nil {
		soForRequest = so
	} else {
		f.logf("注册前刷新 sentinel 失败，用现有 token 提交: %v", err)
	}

	headers := f.commonHeaders("https://auth.openai.com/create-account/password")
	headers["Content-Type"] = "application/json"
	if f.lastSentinelToken != "" {
		headers["openai-sentinel-token"] = f.lastSentinelToken
	}
	if soForRequest != "" {
		headers["openai-sentinel-so-token"] = soForRequest
	}
	payload := map[string]any{"password": password, "username": email}
	body, _ := json.Marshal(payload)
	resp, err := f.doRequest(ctx, "POST", "https://auth.openai.com/api/accounts/user/register", headers, body)
	if err != nil {
		return false, err
	}
	f.trace("register_password", resp)
	if resp.StatusCode != 200 {
		f.logf("密码注册返回 %d: %s", resp.StatusCode, truncate(resp.Text(), 200))
		return false, nil
	}
	f.result.Password = password
	f.logf("密码注册成功")
	return true, nil
}

// ── OTP 收发 ──

// sendEmailOTP GET /email-otp/send（新账号主路径，参照上游 send_otp）。
func (f *Flow) sendEmailOTP(ctx context.Context, referer string) error {
	h := f.commonHeaders(referer)
	h = f.withSentinel(h)
	resp, err := f.doRequest(ctx, "GET", "https://auth.openai.com/api/accounts/email-otp/send", h, nil)
	if err != nil {
		return err
	}
	f.trace("send_email_otp", resp)
	if resp.StatusCode != 200 {
		return flowErrf(resp, KindOTP, "发送 OTP 失败")
	}
	return nil
}

func (f *Flow) sendPasswordlessOTP(ctx context.Context, referer string) (bool, error) {
	h := f.commonHeaders(referer)
	h = f.withSentinel(h)
	h["Content-Type"] = "application/json"
	resp, err := f.doRequest(ctx, "POST", "https://auth.openai.com/api/accounts/passwordless/send-otp", h, []byte(`{}`))
	if err != nil {
		return false, err
	}
	f.trace("send_passwordless_otp", resp)
	return resp.StatusCode == 200, nil
}

func (f *Flow) resendEmailOTP(ctx context.Context, referer string) (bool, error) {
	h := f.commonHeaders(referer)
	h = f.withSentinel(h)
	h["Content-Type"] = "application/json"
	resp, err := f.doRequest(ctx, "POST", "https://auth.openai.com/api/accounts/email-otp/resend", h, []byte(`{}`))
	if err != nil {
		return false, err
	}
	f.trace("resend_email_otp", resp)
	return resp.StatusCode == 200, nil
}

// kickoffOTP 重发策略（对应用户点 resend）。HAR 实测页面用 passwordless/send-otp
// 投递（validate 200 紧随其后的码即此通道所发），优先用它；失败再回退其它接口。
func (f *Flow) kickoffOTP(ctx context.Context, existing bool) bool {
	const verifyRef = "https://auth.openai.com/email-verification"
	if ok, err := f.sendPasswordlessOTP(ctx, verifyRef); ok {
		f.logf("OTP: passwordless/send-otp 成功")
		return true
	} else if err != nil {
		f.logf("OTP: passwordless/send-otp 失败: %v", err)
	}
	if err := f.sendEmailOTP(ctx, verifyRef); err == nil {
		f.logf("OTP: email-otp/send 成功")
		return true
	} else {
		f.logf("OTP: email-otp/send 失败: %v", err)
	}
	if ok, err := f.resendEmailOTP(ctx, verifyRef); ok {
		f.logf("OTP: email-otp/resend 成功")
		return true
	} else if err != nil {
		f.logf("OTP: resend 失败: %v", err)
	}
	return false
}

// verifyOTP POST /email-otp/validate。
func (f *Flow) verifyOTP(ctx context.Context, code string) (map[string]any, error) {
	// validate 必须用 flow=email_otp_validate 的 sentinel token（HAR 实测；
	// 复用 authorize_continue 的 token 会 401）
	if tok, so, err := f.runSentinel(ctx, "email_otp_validate"); err == nil && tok != "" {
		f.lastSentinelToken = tok
		f.lastSentinelSo = so
	}
	h := f.commonHeaders("https://auth.openai.com/email-verification")
	h = f.withSentinel(h)
	h["Content-Type"] = "application/json"
	body, _ := json.Marshal(map[string]any{"code": code})
	resp, err := f.doRequest(ctx, "POST", "https://auth.openai.com/api/accounts/email-otp/validate", h, body)
	if err != nil {
		return nil, err
	}
	f.trace("validate_email_otp", resp)
	if resp.StatusCode != 200 {
		// 打印服务端给出的失败原因（401 常见：invalid_code / challenge 不匹配 / sentinel）
		f.logf("validate HTTP %d body=%s", resp.StatusCode, truncate(resp.Text(), 300))
		return nil, flowErrf(resp, KindOTP, "OTP 验证失败")
	}
	return jsonMap(resp.Body)
}

// waitCodeFor 用指定超时等验证码（用于"先短窗口看服务端是否已自动发码"）。
func (f *Flow) waitCodeFor(ctx context.Context, p codeprovider.Provider, email string, since time.Time, timeout time.Duration, label string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	code, err := p.WaitForOTP(cctx, email, since)
	if err != nil {
		if isTimeout(err) {
			return "", flowErr(KindOTP, "%s 等待验证码超时(%s)", label, timeout)
		}
		return "", flowErr(KindOTP, "%s 收码失败: %v", label, err)
	}
	return code, nil
}

// waitCode 用收码 provider 等验证码（since=现在）。
func (f *Flow) waitCode(ctx context.Context, p codeprovider.Provider, email string, label string) (string, error) {
	return f.waitCodeSince(ctx, p, email, time.Now(), label)
}

// waitCodeSince 用收码 provider 等验证码。lookback<0 表示回看（服务端可能在
// 前一步已自动发码，如 passwordless 模式）。
func (f *Flow) waitCodeSince(ctx context.Context, p codeprovider.Provider, email string, since time.Time, label string) (string, error) {
	timeout := f.cfg.timeout()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	code, err := p.WaitForOTP(cctx, email, since)
	if err != nil {
		if isTimeout(err) {
			return "", flowErr(KindOTP, "%s 等待验证码超时(%s)", label, timeout)
		}
		return "", flowErr(KindOTP, "%s 收码失败: %v", label, err)
	}
	return code, nil
}

func isTimeout(err error) bool {
	return err == context.DeadlineExceeded || err == context.Canceled ||
		strings.Contains(strings.ToLower(err.Error()), "timeout")
}

// createAccount POST /create_account（姓名+生日），返回 continue_url。
func (f *Flow) createAccount(ctx context.Context) (string, error) {
	// create_account 必须用 flow=oauth_create_account 的 sentinel token（HAR 实测）
	if tok, so, err := f.runSentinel(ctx, "oauth_create_account"); err == nil && tok != "" {
		f.lastSentinelToken = tok
		f.lastSentinelSo = so
	}
	f.logf("[8/10] 创建账户...")
	headers := f.commonHeaders("https://auth.openai.com/about-you")
	headers["Content-Type"] = "application/json"
	headers = f.withSentinel(headers)
	payload := map[string]any{"name": randomName(), "birthdate": randomBirthdate()}
	body, _ := json.Marshal(payload)
	resp, err := f.doRequest(ctx, "POST", "https://auth.openai.com/api/accounts/create_account", headers, body)
	if err != nil {
		return "", err
	}
	f.trace("create_account", resp)
	if resp.StatusCode != 200 {
		msg := truncate(resp.Text(), 260)
		if strings.Contains(msg, "registration_disallowed") {
			return "", flowErrf(resp, KindDisallowed, "create_account 被拒绝(registration_disallowed)")
		}
		return "", flowErrf(resp, KindUnexpected, "创建账户失败")
	}
	data, err := jsonMap(resp.Body)
	if err != nil {
		return "", flowErr(KindUnexpected, "create_account 响应非 JSON")
	}
	cu := continueURLOf(data)
	if cu == "" {
		if wid := f.extractWorkspaceID(); wid != "" {
			if next, ok := f.workspaceSelect(ctx, wid); ok && next != "" {
				return next, nil
			}
		}
		return "", flowErr(KindUnexpected, "创建账户后未获取到 continue_url")
	}
	f.logf("账户创建成功")
	return cu, nil
}

// extractWorkspaceID 从 oai-client-auth-session cookie 里解 workspace_id。
func (f *Flow) extractWorkspaceID() string {
	raw := f.sess.cookie("oai-client-auth-session")
	if raw == "" {
		return ""
	}
	for _, seg := range strings.Split(raw, ".") {
		if seg == "" {
			continue
		}
		dec, err := b64urlDecodeJWT(seg)
		if err != nil {
			continue
		}
		if wid := str(dec, "workspace_id"); wid != "" {
			return wid
		}
		if ws, ok := dec["workspaces"].([]any); ok {
			for _, it := range ws {
				if m, ok := it.(map[string]any); ok {
					if wid := str(m, "id"); wid != "" {
						return wid
					}
				}
			}
		}
	}
	return ""
}

func (f *Flow) workspaceSelect(ctx context.Context, workspaceID string) (string, bool) {
	data, _, err := f.doJSON(ctx, "workspace_select", "POST",
		"https://auth.openai.com/api/accounts/workspace/select",
		"https://auth.openai.com/sign-in-with-chatgpt/codex/consent",
		map[string]any{"workspace_id": workspaceID}, nil)
	if err != nil {
		return "", false
	}
	return continueURLOf(data), true
}

// addPhone 最小实现：需要手机号时发码/收码/验证，返回 continue_url。
func (f *Flow) addPhone(ctx context.Context, p codeprovider.Provider) (string, error) {
	if f.cfg.PhoneNumber == "" {
		return "", flowErr(KindPhoneRequired, "需要手机验证(add-phone)，但未配置电话号码（--phone 或 REG_PHONE）")
	}
	f.logf("[add-phone] 发送短信到 %s ...", f.cfg.PhoneNumber)
	data, _, err := f.doJSON(ctx, "add_phone_send", "POST",
		"https://auth.openai.com/api/accounts/add-phone/send",
		"https://auth.openai.com/add-phone",
		map[string]any{"phone_number": f.cfg.PhoneNumber}, nil)
	if err != nil {
		return "", flowErr(KindPhoneRequired, "add-phone/send 失败: %v", err)
	}
	_ = data
	code, err := f.waitCode(ctx, p, f.cfg.PhoneNumber, "短信")
	if err != nil {
		return "", err
	}
	vd, _, err := f.doJSON(ctx, "phone_otp_validate", "POST",
		"https://auth.openai.com/api/accounts/phone-otp/validate",
		"https://auth.openai.com/phone-verification",
		map[string]any{"code": code}, nil)
	if err != nil {
		return "", flowErr(KindPhoneRequired, "phone-otp/validate 失败: %v", err)
	}
	return continueURLOf(vd), nil
}

// followCallbackChain 整页导航：库内自动跟随完整重定向链直到落地（chatgpt.com
// 主页 / 其它 200 页），期间 NextAuth 在 chatgpt.com 域种 session cookie。
// 回调 URL 里的 code 会被随链 GET 消费掉 —— 本项目不做 OAuth refresh 交换，
// 不需要保留 code，因此比上游简单。
func (f *Flow) followCallbackChain(ctx context.Context, start string) (string, string, error) {
	f.logf("跟踪重定向链...")
	headers := f.navHeaders()
	headers["Referer"] = "https://auth.openai.com/"
	delete(headers, "Sec-Fetch-User")
	finalURL, resp, err := f.sess.FollowNavigation(ctx, start, headers, 12)
	if err != nil {
		return "", start, err
	}
	f.trace("redirect_chain", resp)
	f.logf("重定向链落地: %s", truncateURL(finalURL))
	return "", finalURL, nil
}

// reauthorizeForSession 去掉 prompt=login 重新走一遍 authorize 链，让
// NextAuth 用现有 auth 状态直接种 session cookie。
func (f *Flow) reauthorizeForSession(ctx context.Context) (string, error) {
	f.logf("[9.5/10] 重新 authorize 获取 session ...")
	authorizeURL := strings.Replace(f.authURL, "prompt=login", "", 1)
	authorizeURL = strings.Replace(authorizeURL, "&&", "&", -1)
	authorizeURL = strings.Replace(authorizeURL, "?&", "?", -1)
	authorizeURL = strings.TrimSuffix(authorizeURL, "&")
	finalURL, resp, err := f.sess.RedirectHops(ctx, authorizeURL, map[string]string{
		"Referer":    "https://chatgpt.com/",
		"User-Agent": f.profile.UserAgent,
	}, 12)
	if err != nil {
		return "", err
	}
	f.trace("reauthorize", resp)
	return finalURL, nil
}

// consumeCallback GET callback 链让 NextAuth 写 session cookie。
func (f *Flow) consumeCallback(ctx context.Context, callbackURL string) {
	if callbackURL == "" || !strings.Contains(callbackURL, "code=") {
		return
	}
	current := callbackURL
	for hop := 0; hop < 8; hop++ {
		h := map[string]string{
			"Accept":     "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
			"Referer":    "https://auth.openai.com/",
			"User-Agent": f.profile.UserAgent,
		}
		resp, err := f.doRequest(ctx, "GET", current, h, nil)
		if err != nil {
			return
		}
		f.trace(fmt.Sprintf("consume_callback_hop_%d", hop+1), resp)
		if resp.StatusCode < 300 || resp.StatusCode >= 400 {
			return
		}
		next := resolveLocation(current, resp.Location())
		if next == "" {
			return
		}
		current = next
		if u, err := parseURL(current); err == nil {
			if strings.Contains(u.Host, "chatgpt.com") && !strings.Contains(current, "/api/auth/callback") {
				if _, err := f.sess.Get(ctx, current, nil); err == nil {
					_ = err
				}
				break
			}
		}
	}
}

// getAuthSession 拉 /api/auth/session，落 result。
func (f *Flow) getAuthSession(ctx context.Context) {
	f.logf("[10/10] 获取认证 Session（GET /api/auth/session）...")
	data, resp, err := f.doJSON(ctx, "chatgpt_auth_session", "GET",
		"https://chatgpt.com/api/auth/session", "https://chatgpt.com/", nil, nil)
	if err != nil || resp.StatusCode != 200 {
		f.logf("get_auth_session 失败: %v", err)
		return
	}
	cookieST := f.sess.cookie("__Secure-next-auth.session-token")
	jsonST := str(data, "sessionToken")
	if jsonST == "" {
		jsonST = str(data, "session_token")
	}
	if cookieST != "" {
		f.result.SessionToken = cookieST
	}
	if jsonST != "" {
		f.result.SessionToken = jsonST
	}
	at := str(data, "accessToken")
	if at == "" {
		at = str(data, "access_token")
	}
	if at != "" {
		f.result.AccessToken = at
	}
	f.logf("session: st=%s at=%s", map[bool]string{true: "有", false: "无"}[f.result.SessionToken != ""],
		map[bool]string{true: "有", false: "无"}[f.result.AccessToken != ""])
}

// ── 注册后补全：加密码 + 绑 TOTP 2FA（HAR 实测接口） ──

// backendAPIHeaders chatgpt.com/backend-api 请求头（会话 cookie + Bearer + oai-device-id）。
func (f *Flow) backendAPIHeaders() map[string]string {
	h := f.commonHeaders("https://chatgpt.com/")
	h["Content-Type"] = "application/json"
	h["Accept"] = "*/*"
	h["Origin"] = "https://chatgpt.com"
	h["Referer"] = "https://chatgpt.com/"
	h["oai-device-id"] = f.deviceID
	h["oai-did"] = f.deviceID
	h["oai-language"] = f.profile.Language
	h["Sec-Fetch-Dest"] = "empty"
	h["Sec-Fetch-Mode"] = "cors"
	h["Sec-Fetch-Site"] = "same-origin"
	if f.accountID != "" {
		h["chatgpt-account-id"] = f.accountID
	}
	// HAR 导出把 cookie/authorization 全剥了（159 个 backend-api 请求一个都没有），
	// 实际 web 客户端带 Bearer；带上 access_token，无 token 时回落纯 cookie。
	if f.result.AccessToken != "" {
		h["Authorization"] = "Bearer " + f.result.AccessToken
	}
	return h
}

// fetchAccountID GET /backend-api/wham/accounts/check 取 default_account_id。
func (f *Flow) fetchAccountID(ctx context.Context) string {
	if f.accountID != "" {
		return f.accountID
	}
	resp, err := f.doRequest(ctx, "GET", "https://chatgpt.com/backend-api/wham/accounts/check",
		f.backendAPIHeaders(), nil)
	if err != nil {
		return ""
	}
	f.trace("accounts_check", resp)
	data, err := jsonMap(resp.Body)
	if err != nil {
		return ""
	}
	if id := str(data, "default_account_id"); id != "" {
		f.accountID = id
	}
	return f.accountID
}

// addPassword 给 passwordless 新号补密码：复刻 HAR 的 post_login_add_password
// 重授权流程（中途落到 /email-verification 需再过一次邮箱 OTP）。
// 直提 password/add 实测返回 400 invalid_auth_step——服务端要求必须走重授权链。
func (f *Flow) addPassword(ctx context.Context, p codeprovider.Provider, email string) error {
	if f.authURL == "" {
		return flowErr(KindUnexpected, "无 authURL，无法补密码")
	}
	pwd := randomPassword()

	u := delQueryParam(f.authURL, "prompt")
	u = addQueryParam(u, "post_login_add_password", "true")
	h := f.navHeaders()
	h["Referer"] = "https://chatgpt.com/"
	finalURL, resp, err := f.sess.FollowNavigation(ctx, u, h, 10)
	if err != nil {
		return wrapErr(KindNetwork, err)
	}
	f.trace("add_password_authorize", resp)
	f.logf("补密码 authorize 落地: %s", truncateURL(finalURL))

	// 中途 OTP：HAR 里 post_login_add_password 会再过一次邮箱验证
	if strings.Contains(finalURL, "email-verification") {
		f.logf("补密码中途遇 OTP 验证")
		if ok, err := f.sendPasswordlessOTP(ctx, "https://auth.openai.com/email-verification"); !ok {
			f.logf("passwordless/send-otp 未成功(%v)，回退 email-otp/send", err)
			_ = f.sendEmailOTP(ctx, "https://auth.openai.com/email-verification")
		}
		code, err := f.waitCode(ctx, p, email, "邮箱(补密码)")
		if err != nil {
			return err
		}
		if _, err := f.verifyOTP(ctx, code); err != nil {
			return err
		}
		f.logf("补密码中途 OTP 验证通过")
	}

	return f.submitPassword(ctx, pwd)
}

// submitPassword 打 password_reset sentinel 并提交 password/add；
// 成功后跟随 continue_url 刷新会话。
func (f *Flow) submitPassword(ctx context.Context, pwd string) error {
	if _, _, err := f.runSentinel(ctx, "password_reset"); err != nil {
		f.logf("补密码 sentinel 失败，用现有 token 提交: %v", err)
	}
	headers := f.commonHeaders("https://auth.openai.com/")
	headers["Content-Type"] = "application/json"
	headers["Origin"] = "https://auth.openai.com"
	headers = f.withSentinel(headers)
	body, _ := json.Marshal(map[string]any{"password": pwd})
	resp, err := f.doRequest(ctx, "POST", "https://auth.openai.com/api/accounts/password/add", headers, body)
	if err != nil {
		return err
	}
	f.trace("password_add", resp)
	if resp.StatusCode != 200 {
		// password_already_set：账号本来就有密码（池里回收的老号）——
		// 原密码不可知，Password 字段留空，不算失败。
		if strings.Contains(resp.Text(), "password_already_set") {
			f.logf("账号已有密码（password_already_set），跳过设置")
			return nil
		}
		return flowErrf(resp, KindUnexpected, "password/add 失败")
	}
	data, _ := jsonMap(resp.Body)
	f.result.Password = pwd
	// password/add 必作废注册时的 at（实测两次 mfa 401 token_revoked；
	// session cookie 还活着但里面的 at 是旧的），必须跟 continue_url 回跳
	// 重新登录拿新会话。postSetup 里还留了 401→回跳重试的兜底。
	f.passwordContinueURL = continueURLOf(data)
	if f.passwordContinueURL != "" {
		if _, _, err := f.followCallbackChain(ctx, normalizeContinueURL(f.passwordContinueURL)); err != nil {
			f.logf("补密码后回跳失败: %v", err)
		} else {
			f.passwordContinueURL = ""
		}
	}
	f.getAuthSession(ctx)
	return nil
}

// enrollTOTP 绑验证器：mfa/enroll 拿 secret+session_id → 本地算 TOTP → activate_enrollment。
// 先查 mfa_info：已有 totp 因子则跳过（secret 服务端不回吐，拿不回）。
func (f *Flow) enrollTOTP(ctx context.Context) error {
	if f.result.SessionToken == "" && f.result.AccessToken == "" {
		return flowErr(KindUnexpected, "无会话凭证，无法绑 2FA")
	}
	f.fetchAccountID(ctx)
	post := func(rawURL string, payload any) (*Resp, error) {
		body, _ := json.Marshal(payload)
		return f.doRequest(ctx, "POST", rawURL, f.backendAPIHeaders(), body)
	}

	// 已有 TOTP 因子（老号重登）→ 跳过，不再重复绑定
	if resp, err := f.doRequest(ctx, "GET", "https://chatgpt.com/backend-api/accounts/mfa_info",
		f.backendAPIHeaders(), nil); err == nil && resp.StatusCode == 200 {
		if info, err := jsonMap(resp.Body); err == nil {
			if factors := dict(info, "factors"); factors != nil {
				if totps, ok := factors["totp"].([]any); ok && len(totps) > 0 {
					return flowErr(KindUnexpected, "账号已有 TOTP 因子，跳过绑定")
				}
			}
		}
	}

	resp, err := post("https://chatgpt.com/backend-api/accounts/mfa/enroll",
		map[string]any{"factor_type": "totp", "source": "settings"})
	if err != nil {
		return err
	}
	f.trace("mfa_enroll", resp)
	if resp.StatusCode != 200 {
		return flowErrf(resp, KindUnexpected, "mfa/enroll 失败")
	}
	data, err := jsonMap(resp.Body)
	if err != nil {
		return flowErr(KindUnexpected, "mfa/enroll 响应非 JSON")
	}
	secret := str(data, "secret")
	sessionID := str(data, "session_id")
	if secret == "" || sessionID == "" {
		return flowErr(KindUnexpected, "mfa/enroll 未返回 secret/session_id")
	}

	// 本地算 TOTP 提交激活；跨 30s 窗口失败则换下一周期码重试一次
	var last *Resp
	for attempt := 0; attempt < 2; attempt++ {
		code, err := totpCode(secret, time.Now().Add(time.Duration(attempt*30)*time.Second))
		if err != nil {
			return flowErr(KindUnexpected, "TOTP 计算失败: %v", err)
		}
		resp2, err := post("https://chatgpt.com/backend-api/accounts/mfa/user/activate_enrollment",
			map[string]any{"factor_type": "totp", "session_id": sessionID, "code": code, "source": "settings"})
		if err != nil {
			return err
		}
		f.trace("mfa_activate", resp2)
		if resp2.StatusCode == 200 {
			if d, err := jsonMap(resp2.Body); err == nil && str(d, "success") == "true" {
				f.result.TOTPSecret = secret
				return nil
			}
		}
		last = resp2
	}
	return flowErrf(last, KindUnexpected, "mfa activate 失败")
}

// postSetup 补密码 + 绑 TOTP + 拉 session；均非致命，失败只记日志。
// 顺序刻意如此：passwordless 新号在回调链后拉 session 拿到的 at 会被
// password/add 作废，所以先补密码（其内部回跳 + 拉 session），
// 密码变体（user/register 已设密码）和补密码失败的号才在这里兜底拉 session。
func (f *Flow) postSetup(ctx context.Context, p codeprovider.Provider, email string) {
	if f.result.Password == "" {
		if err := f.addPassword(ctx, p, email); err != nil {
			f.logf("补密码失败(非致命): %v", err)
		} else {
			f.logf("已补密码")
		}
	}
	if !f.result.HasPartial() {
		f.getAuthSession(ctx)
	}
	if f.result.TOTPSecret == "" {
		if err := f.enrollTOTP(ctx); err != nil {
			// 旧 at 被 password/add 作废且 cookie 没续上 → 回跳 continue_url 拿新会话重试
			var fe *FlowError
			if asFlowError(err, &fe) && fe.HTTP == 401 && f.passwordContinueURL != "" {
				f.logf("mfa 401（旧 at 已作废），回跳 continue_url 换新会话重试")
				if _, _, err2 := f.followCallbackChain(ctx, normalizeContinueURL(f.passwordContinueURL)); err2 == nil {
					f.getAuthSession(ctx)
					f.passwordContinueURL = ""
					err = f.enrollTOTP(ctx)
				}
			}
			if err != nil {
				f.logf("绑定 2FA 失败(非致命): %v", err)
			} else {
				f.logf("已绑定 TOTP 2FA")
			}
		} else {
			f.logf("已绑定 TOTP 2FA")
		}
	}
}

// ── 主流程 ──

// RunRegister 注册一个账号并返回凭证。严格按浏览器 HAR 实测的成功流程：
//
//	GET  /api/accounts/authorize?...&login_hint=<email>&prompt=login&screen_hint=login_or_signup
//	     → 302 /email-verification（服务端据 login_hint 自动发码，全程无发码请求）
//	POST /api/accounts/email-otp/validate  {"code":"..."}       (openai-sentinel-token)
//	POST /api/accounts/create_account      {"name":..,"birthdate":..}  (openai-sentinel-token)
//	→ 跟随 callback 链拉 session 提取 access_token
//
// email: 用来注册的邮箱；p: 收码 provider。
func (f *Flow) RunRegister(ctx context.Context, email string, p codeprovider.Provider) (*Result, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer f.closeSandbox()

	// 0) 网络预检（失败不阻断）
	f.renewSession()
	f.checkProxyAndLoc(ctx)

	// 1) warmup（种 oai-did / chatgpt.com 会话）
	if err := f.warmup(ctx); err != nil {
		return f.maybeResult(), err
	}

	// 2) csrf + 授权地址（含 login_hint=email，由 chatgpt.com/api/auth/signin/openai 生成）
	if err := f.getCSRF(ctx); err != nil {
		return f.maybeResult(), err
	}
	f.result.CSRFToken = f.csrfToken
	if err := f.getAuthURL(ctx, email); err != nil {
		return f.maybeResult(), err
	}

	// 3) 打开授权地址：服务端据 login_hint 自动发码并 302 到 /email-verification
	//    （HAR 成功流程没有 authorize/continue、也没有主动发码请求）
	f.logf("[3/10] 打开授权地址（服务端自动发码）...")
	navH := f.navHeaders()
	navH["Referer"] = "https://chatgpt.com/"
	navResp, err := f.doRequest(ctx, "GET", f.authURL, navH, nil)
	if err != nil {
		return f.maybeResult(), err
	}
	f.logf("授权链最终: %s", navResp.FinalURL)

	// 授权链落在 /log-in/* = 上游视该邮箱为已注册账号（登录流）。
	// 新鲜邮箱只会进 create-account/password 或 email-verification。
	// 在这里提前判死，省掉发码→OTP→sentinel→建账户整轮空转。
	if strings.Contains(navResp.FinalURL, "/log-in") {
		return f.maybeResult(), errors.New("invalid_auth_step: 授权链落登录页，邮箱已注册")
	}

	// 注：authorize 是纯 GET，不需要 sentinel（HAR 实测）；
	// validate / create_account 各自在请求前生成对应 flow 的 token。
	// 4) 按落地页分两条注册变体：
	//    a) create-account/password = 密码注册变体：先 user/register 设密码，
	//       服务端进入 email_otp_send 状态后才发码；
	//    b) email-verification = passwordless：页面挂载自动发码，
	//       这里不能调 user/register（invalid_auth_step），密码等建完号走
	//       post_login_add_password 补。
	sentAt := time.Now()
	if strings.Contains(navResp.FinalURL, "create-account/password") {
		f.logf("[4/10] 密码注册变体（create-account/password）...")
		if ok, rerr := f.registerPassword(ctx, email); !ok || rerr != nil {
			f.logf("user/register 设密码失败(%v)", rerr)
		}
		sentAt = time.Now()
		f.kickoffOTP(ctx, false)
	} else {
		f.logf("[4/10] 触发发码（页面挂载 passwordless/send-otp）...")
		if ok, err := f.sendPasswordlessOTP(ctx, "https://auth.openai.com/email-verification"); !ok {
			f.logf("passwordless/send-otp 未成功(%v)，回退 email-otp/send", err)
			_ = f.sendEmailOTP(ctx, "https://auth.openai.com/email-verification")
		}
	}

	code, err := f.waitCodeSince(ctx, p, email, sentAt.Add(-20*time.Second), "邮箱")
	if err != nil {
		return f.maybeResult(), err
	}

	// 5) 验码 POST /api/accounts/email-otp/validate
	//    401/409 = 码错/失效 → 等同用户点 resend：passwordless/send-otp 再来一轮
	if _, err := f.verifyOTP(ctx, code); err != nil {
		var fe *FlowError
		if asFlowError(err, &fe) && (fe.HTTP == 401 || fe.HTTP == 409) {
			f.logf("OTP 首次验证失败(http %d)，resend 重试", fe.HTTP)
			f.kickoffOTP(ctx, false)
			code2, err2 := f.waitCode(ctx, p, email, "邮箱(重试)")
			if err2 != nil {
				return f.maybeResult(), err2
			}
			if _, err3 := f.verifyOTP(ctx, code2); err3 != nil {
				return f.maybeResult(), err3
			}
		} else {
			return f.maybeResult(), err
		}
	}
	f.logf("[6/10] OTP 验证成功")

	// 6) 建号 POST /api/accounts/create_account（浏览器先导航 /about-you 再提交）
	f.logf("[7/10] 打开 about-you 页...")
	if nav, err := f.doRequest(ctx, "GET", "https://auth.openai.com/about-you", f.navHeaders(), nil); err == nil {
		f.trace("about_you_page", nav)
	}
	cu, err := f.createAccount(ctx)
	if err != nil {
		var fe *FlowError
		// 409 = 账号已存在（半成品号重跑）→ 重新授权拿会话链，不判失败
		if asFlowError(err, &fe) && fe.HTTP == 409 {
			f.logf("create_account 409（账号已存在），reauthorize 取会话")
			if reauth, err2 := f.reauthorizeForSession(ctx); err2 == nil {
				cu = reauth
				err = nil
			} else {
				f.logf("reauthorize 兜底失败: %v", err2)
			}
		}
	}
	if err != nil {
		var fe *FlowError
		if asFlowError(err, &fe) && fe.Kind == KindDisallowed {
			f.logf("create_account 被拒绝，尝试 reauthorize 兜底")
			if reauth, err2 := f.reauthorizeForSession(ctx); err2 == nil {
				cu = reauth
			} else {
				return f.maybeResult(), err
			}
		} else {
			return f.maybeResult(), err
		}
	}
	if isAddPhoneState(cu, f.pageType) {
		cu2, err := f.addPhone(ctx, p)
		if err != nil {
			return f.maybeResult(), err
		}
		cu = cu2
	}

	// 7) 重定向链（库内跟随、自动消费 callback）。
	//    注意先不拉 session：passwordless 号的 at 会被随后的 password/add
	//    作废（token_revoked），session 交给 postSetup 在补密码后统一拉。
	f.logf("[9/10] 跟踪重定向链...")
	if _, _, err := f.followCallbackChain(ctx, normalizeContinueURL(cu)); err != nil {
		return f.maybeResult(), err
	}

	// 8) 注册后补全：补密码（passwordless 号）→ 拉 session → 绑 TOTP 2FA
	f.postSetup(ctx, p, email)

	f.result.Email = email
	if !f.result.HasPartial() {
		f.logf("未取到凭证，reauthorize 兜底一次")
		if _, err := f.reauthorizeForSession(ctx); err == nil {
			f.getAuthSession(ctx)
		}
	}
	if !f.result.IsValid() && !f.result.HasPartial() {
		return f.maybeResult(), flowErr(KindUnexpected, "流程完成但未获取到凭证")
	}
	f.logf("注册流程完成!")
	return &f.result, nil
}

// runExistingLogin 已有账号走 OTP 登录（allow-login 分支，最小实现）。
func (f *Flow) runExistingLogin(ctx context.Context, email string, p codeprovider.Provider) error {
	mode := strings.ToLower(f.existingMode)
	f.logf("[existing] 已有账号 OTP 登录模式=%s", mode)

	// passwordless 系：authorize/continue 已触发服务端发码，先回看短窗口等邮件，
	// 只有超时才主动 resend（主动 resend 会新建 challenge，旧邮件立即失效——上游踩过的坑）
	passwordless := mode == "passwordless_login" || mode == "passwordless_signup"

	var code string
	var err error
	if passwordless {
		code, err = f.waitCodeSince(ctx, p, email, time.Now().Add(-15*time.Second), "邮箱(login 回看)")
	} else {
		if !f.kickoffOTP(ctx, true) {
			return flowErr(KindOTP, "已有账号 OTP 发送失败")
		}
		code, err = f.waitCode(ctx, p, email, "邮箱(login)")
	}
	if err != nil {
		// 超时/失败 → 主动重发后再等一轮
		f.logf("[existing] 首次未等到 OTP(%v)，主动 resend 重试", err)
		if !f.kickoffOTP(ctx, true) {
			return flowErr(KindOTP, "已有账号重发 OTP 失败")
		}
		code, err = f.waitCode(ctx, p, email, "邮箱(login retry)")
		if err != nil {
			return err
		}
	}
	vd, err := f.verifyOTP(ctx, code)
	if err != nil {
		var fe *FlowError
		if asFlowError(err, &fe) && (fe.HTTP == 401 || fe.HTTP == 409) {
			f.logf("[existing] OTP 首次验证失败(http %d)，重发重试", fe.HTTP)
			f.kickoffOTP(ctx, true)
			code, err = f.waitCode(ctx, p, email, "邮箱(login verify retry)")
			if err != nil {
				return err
			}
			vd, err = f.verifyOTP(ctx, code)
			if err != nil {
				return err
			}
		} else {
			return err
		}
	}
	cu := normalizeContinueURL(continueURLOf(vd))
	if isAddPhoneState(cu, pageTypeOf(vd)) {
		cu2, err := f.addPhone(ctx, p)
		if err != nil {
			return err
		}
		cu = cu2
	}
	if cu == "" {
		if _, err := f.reauthorizeForSession(ctx); err != nil {
			f.logf("[existing] reauthorize 兜底失败: %v", err)
		}
	}
	if _, _, err := f.followCallbackChain(ctx, cu); err != nil {
		return err
	}
	f.getAuthSession(ctx)
	if !f.result.HasPartial() {
		if _, err := f.reauthorizeForSession(ctx); err == nil {
			f.getAuthSession(ctx)
		}
	}
	f.result.Email = email
	if !f.result.IsValid() && !f.result.HasPartial() {
		return flowErr(KindUnexpected, "登录流程完成但未获取到凭证")
	}
	f.postSetup(ctx, p, email)
	return nil
}

func (f *Flow) maybeResult() *Result { return &f.result }

func isAddPhoneState(continueURL, pageType string) bool {
	cu := strings.ToLower(continueURL)
	pt := strings.ToLower(pageType)
	return pt == "add_phone" || strings.Contains(cu, "add-phone")
}

var _ = io.Discard
