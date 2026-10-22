package aistudio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// StorageStateFromCookieHeader 把浏览器导出的 Cookie 头串转成 storage state JSON。
func StorageStateFromCookieHeader(raw string) ([]byte, error) {
	// BOM(U+FEFF)/零宽空格(U+200B)等不可见字符混进 cookie 名会毒化签名，
	// 从剪贴板/文本工具来的串逐段剥掉。
	const invisible = " \uFEFF\u200B\t\r\n"
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "Cookie:")
	var cookies []StateCookie
	for _, pair := range strings.Split(raw, ";") {
		pair = strings.Trim(pair, invisible)
		if pair == "" {
			continue
		}
		name, value, found := strings.Cut(pair, "=")
		name = strings.Trim(name, invisible)
		if !found || name == "" {
			continue
		}
		cookies = append(cookies, StateCookie{
			Name: name, Value: value,
			Domain: ".google.com", Path: "/",
			Expires: -1, Secure: true,
		})
	}
	if len(cookies) == 0 {
		return nil, fmt.Errorf("cookie 为空")
	}
	state := StorageState{Cookies: cookies}
	if err := state.Validate(); err != nil {
		return nil, err
	}
	return state.MarshalJSON()
}

// ProbeResult 免 WAA 的账号健康探测结果
type ProbeResult struct {
	Tier        BenefitTier
	ModelCount  int
	Email       string // www.google.com 页面解析出的账号邮箱(可能为空)
	StorageJSON []byte // 探测后已合并 Set-Cookie 的最新凭据
}

var googleEmailPattern = regexp.MustCompile(`[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}`)

// Probe 轻量探测:首页取 API key → ListModels + GetAiStudioBenefitTier,不起 WAA VM。
// 首页跳账号登录页 = 凭据失效,返回 ErrAuth。
func Probe(ctx context.Context, storageJSON []byte, proxy string) (*ProbeResult, error) {
	var state StorageState
	if err := state.UnmarshalJSON(storageJSON); err != nil {
		return nil, fmt.Errorf("凭据不是有效 storage state: %w", err)
	}
	if err := state.Validate(); err != nil {
		return nil, err
	}
	client, err := NewProxyHTTPClient(proxy)
	if err != nil {
		return nil, err
	}
	// 手动跟随重定向,识别登录页跳转
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Hostname() == "accounts.google.com" {
			return fmt.Errorf("%w: %s", ErrAuth, req.URL.String())
		}
		if len(via) >= 5 {
			return fmt.Errorf("跳转次数过多")
		}
		return nil
	}
	do := func(method, target string, body io.Reader, headers http.Header) (int, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, method, target, body)
		if err != nil {
			return 0, nil, err
		}
		req.Header = headers.Clone()
		if cookieHeader, err := state.CookieHeader(target, time.Now()); err == nil && cookieHeader != "" {
			req.Header.Set("Cookie", cookieHeader)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = state.MergeSetCookieHeaders(resp.Header.Values("Set-Cookie"), target, time.Now())
		return resp.StatusCode, raw, err
	}

	pageHeaders := http.Header{
		"User-Agent":                {publicDiscoveryUserAgent},
		"Accept":                    {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
		"Upgrade-Insecure-Requests": {"1"},
		"Sec-Fetch-Dest":            {"document"},
		"Sec-Fetch-Mode":            {"navigate"},
		"Sec-Fetch-Site":            {"none"},
	}
	status, body, err := do(http.MethodGet, aiStudioOrigin+"/", nil, pageHeaders)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, fmt.Errorf("%w: AI Studio 页面返回 HTTP %d", ErrAuth, status)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("AI Studio 页面返回 HTTP %d", status)
	}
	match := makerSuiteAPIKeyPattern.FindSubmatch(body)
	if len(match) != 2 {
		return nil, fmt.Errorf("AI Studio 页面缺少 WIu0Nc")
	}
	apiKey := string(match[1])

	rpc := func(method string, payload []byte) (int, []byte, error) {
		authz, err := NewSigner().Authorization(state)
		if err != nil {
			return 0, nil, err
		}
		visitID, _ := newVisitID()
		h := http.Header{
			"User-Agent":          {publicDiscoveryUserAgent},
			"X-Aistudio-Visit-Id": {visitID},
			"X-Goog-Api-Key":      {apiKey},
			"X-Goog-Authuser":     {"0"},
			"X-User-Agent":        {"grpc-web-javascript/0.1"},
			"Authorization":       {authz},
			"Content-Type":        {JSONProtobufContentType},
			"Accept":              {"*/*"},
			"Referer":             {aiStudioOrigin + "/"},
			"Origin":              {aiStudioOrigin},
			"Sec-Fetch-Dest":      {"empty"},
			"Sec-Fetch-Mode":      {"cors"},
			"Sec-Fetch-Site":      {"same-site"},
		}
		return do(http.MethodPost, MakerSuiteRPCBase+method, strings.NewReader(string(payload)), h)
	}

	status, body, err = rpc("ListModels", []byte("[]"))
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return nil, fmt.Errorf("%w: %s", ErrAuth, DecodeRPCError("ListModels", status, body))
		}
		return nil, DecodeRPCError("ListModels", status, body)
	}
	catalog, err := parseModelCatalog(strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	result := &ProbeResult{ModelCount: len(catalog.models)}

	status, body, err = rpc("GetAiStudioBenefitTier", []byte("[]"))
	if err == nil && status == http.StatusOK {
		if tier, terr := decodeBenefitTier(body); terr == nil {
			result.Tier = tier
		}
	}
	// 顺带从 www.google.com 首页抓账号邮箱做显示名
	if status, body, err := do(http.MethodGet, "https://www.google.com/", nil, pageHeaders); err == nil && status == http.StatusOK {
		if m := googleEmailPattern.Find(body); len(m) > 0 {
			result.Email = string(m)
		}
	}
	result.StorageJSON, _ = state.MarshalJSON()
	return result, nil
}

// RefreshCookies 轻量会话重放(参考 flow2api 纯协议刷新):
// 首页导航 + 静态资源预取触发 Set-Cookie 轮转,并调 RotateCookies 把短命的
// __Secure-1PSIDTS 轮转出来。浏览器由 JS 自动完成，纯 HTTP 导航不会触发。
func rotate1PSIDTS(ctx context.Context, client *http.Client, state *StorageState) error {
	now := time.Now()
	// 必须带 accounts.google.com 的完整 cookie jar。实测只带 __Secure-1PSID
	// 单条时 RotateCookies 永远回 403；带全量 cookie 才会按真实会话返回
	// 200(+新 PSIDTS) 或 401(会话已死)。
	cookieHeader, err := state.CookieHeader("https://accounts.google.com/", now)
	if err != nil || strings.TrimSpace(cookieHeader) == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://accounts.google.com/RotateCookies", strings.NewReader(`[000,"-0000000000000000000"]`))
	if err != nil {
		return err
	}
	req.Header = http.Header{
		"accept":          {"*/*"},
		"accept-language": {"en-US,en;q=0.9"},
		"content-type":    {"application/json"},
		"cookie":          {cookieHeader},
		"origin":          {"https://accounts.google.com"},
		"referer":         {"https://accounts.google.com/"},
		"sec-fetch-dest":  {"empty"},
		"sec-fetch-mode":  {"cors"},
		"sec-fetch-site":  {"same-origin"},
		"user-agent":      {publicDiscoveryUserAgent},
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("RotateCookies HTTP %d", resp.StatusCode)
	}
	return state.MergeSetCookieHeaders(resp.Header.Values("Set-Cookie"), "https://accounts.google.com/", now)
}

// 无流量时的保活/续期。返回 (最新凭据, 账号邮箱, error)。
func RefreshCookies(ctx context.Context, storageJSON []byte, proxy string) ([]byte, string, error) {
	var state StorageState
	if err := state.UnmarshalJSON(storageJSON); err != nil {
		return nil, "", fmt.Errorf("凭据不是有效 storage state: %w", err)
	}
	client, err := NewProxyHTTPClient(proxy)
	if err != nil {
		return nil, "", err
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Hostname() == "accounts.google.com" {
			return fmt.Errorf("%w: %s", ErrAuth, req.URL.String())
		}
		if len(via) >= 5 {
			return fmt.Errorf("跳转次数过多")
		}
		return nil
	}
	var email string
	get := func(target string, headers http.Header) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return err
		}
		req.Header = headers.Clone()
		if cookieHeader, err := state.CookieHeader(target, time.Now()); err == nil && cookieHeader != "" {
			req.Header.Set("Cookie", cookieHeader)
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("%w: %s 返回 HTTP %d", ErrAuth, target, resp.StatusCode)
		}
		if email == "" {
			if m := googleEmailPattern.Find(body); len(m) > 0 {
				email = string(m)
			}
		}
		return state.MergeSetCookieHeaders(resp.Header.Values("Set-Cookie"), target, time.Now())
	}
	pageHeaders := http.Header{
		"User-Agent":                {publicDiscoveryUserAgent},
		"Accept":                    {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
		"Upgrade-Insecure-Requests": {"1"},
		"Sec-Fetch-Dest":            {"document"},
		"Sec-Fetch-Mode":            {"navigate"},
		"Sec-Fetch-Site":            {"none"},
	}
	if err := get(aiStudioOrigin+"/", pageHeaders); err != nil {
		return nil, "", err
	}
	// 先轮转 1PSIDTS（浏览器 JS 同款）。rotate 失败不阻断导航，但验签失败时
	// 会把 rotate 的真实状态一起带出来，便于定位是 403 还是会话已死。
	rotErr := rotate1PSIDTS(ctx, client, &state)
	// 带凭据的二级导航,多蹭一轮 Set-Cookie
	subHeaders := http.Header{
		"User-Agent":     {publicDiscoveryUserAgent},
		"Accept":         {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
		"Sec-Fetch-Dest": {"document"},
		"Sec-Fetch-Mode": {"navigate"},
		"Sec-Fetch-Site": {"same-origin"},
		"Referer":        {aiStudioOrigin + "/"},
	}
	_ = get(aiStudioOrigin+"/prompts/new_chat", subHeaders)
	// google.com 首页顺带抓账号邮箱(AI Studio 页里没有明文邮箱)
	if email == "" {
		_ = get("https://www.google.com/", pageHeaders)
	}
	fresh, err := state.MarshalJSON()
	if err != nil {
		return nil, "", err
	}
	// 回写前验签：导航能蹭到 Set-Cookie 不等于登录态还活着（Google 会话过期时
	// 导航照样 200，只是变成匿名）。必须用续期后的 cookie 真打一次 ListModels，
	// 仍 401/403 就直接返回 ErrAuth——否则会把死凭据当"续期成功"回写库，
	// 下一次生成 401 才判死，日志里就成了"续期失败"却查不到原因。
	if res, perr := Probe(ctx, fresh, proxy); perr != nil {
		if errors.Is(perr, ErrAuth) {
			if rotErr != nil {
				return nil, "", fmt.Errorf("%w: 续期后 ListModels 仍 401（RotateCookies: %v）", ErrAuth, rotErr)
			}
			return nil, "", fmt.Errorf("%w: 续期后 ListModels 仍 401，登录态已失效", ErrAuth)
		}
		return nil, "", perr
	} else if email == "" {
		email = res.Email
	}
	return fresh, email, nil
}
