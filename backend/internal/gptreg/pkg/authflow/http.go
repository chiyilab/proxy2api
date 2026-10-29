package authflow

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
)

// TransportProfile 是 TLS/HTTP2 指纹预设（tls-client 命名）。
// 必须与 ChromeProfile 里对外宣称的 Chrome 大版本一致（当前 146）。
var TransportProfile = profiles.Chrome_146

// Resp 是一次 HTTP 请求的完整响应（体已读完）。
type Resp struct {
	StatusCode int
	Body       []byte
	Header     http.Header
	FinalURL   string
}

func (r *Resp) Location() string {
	if r == nil {
		return ""
	}
	return r.Header.Get("Location")
}

func (r *Resp) RequestID() string {
	if r == nil {
		return ""
	}
	return r.Header.Get("X-Request-Id")
}

func (r *Resp) Text() string {
	if r == nil {
		return ""
	}
	return string(r.Body)
}

func (r *Resp) ContentType() string {
	if r == nil {
		return ""
	}
	return r.Header.Get("Content-Type")
}

// Session 是一个带 Chrome TLS+HTTP2 指纹 + cookie jar 的会话（tls-client 后端）。
// 每次 Do 都可能被代理链路"TLS 瞬断"击中——只在原会话上重试，绝不重建
// （重建会丢 oai-did/csrf，下游直接 409 invalid_state）。
type Session struct {
	client tls_client.HttpClient
	Proxy  string
}

// cookieProbeHosts 是 cookie()/预种 cookie 的候选域名（忽略 domain 细节，
// 按名取第一个非空）。
var cookieProbeHosts = []string{
	"https://chatgpt.com", "https://auth.openai.com",
	"https://sentinel.openai.com", "https://www.chatgpt.com", "https://openai.com",
}

var tlsErrMarkers = []string{
	"curl: (35)", "tls connect error", "openssl_internal", "sslerror",
	"tls error", "tls: handshake", "during tls handshake", "connection closed",
	"connection reset", "broken pipe", "unexpected eof", "server misbehaving",
	"eof", "i/o timeout", "proxyconnect", "socks connect", "socks5",
}

func isTLSTransient(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, m := range tlsErrMarkers {
		if strings.Contains(msg, m) {
			return true
		}
	}
	return false
}

// NewSession 新建指纹会话。proxy 支持 http:// / https:// / socks4:// /
// socks4a:// / socks5:// / socks5h://。
// 重定向交给库内自动跟随（上限 20）。
func NewSession(proxy string) (*Session, error) {
	return NewSessionWithCookies(proxy, nil)
}

// NewSessionWithCookies 新建指纹会话并预种 cookie（跨域各种一份，用于恢复
// 已持久化的登录上下文）。
func NewSessionWithCookies(proxy string, cookies map[string]string) (*Session, error) {
	proxy = strings.TrimSpace(proxy)
	opts := []tls_client.HttpClientOption{
		tls_client.WithClientProfile(TransportProfile),
		tls_client.WithCookieJar(tls_client.NewCookieJar()),
		tls_client.WithTimeoutSeconds(60),
		tls_client.WithCustomRedirectFunc(func(_ *fhttp.Request, via []*fhttp.Request) error {
			if len(via) >= 20 {
				return fmt.Errorf("stopped after 20 redirects")
			}
			return nil
		}),
	}
	if proxy != "" {
		// tls-client 默认不走 HTTP/3（QUIC 只在 WithProtocolRacing 时启用），
		// 显式禁用是双保险：CONNECT/socks 隧道只承载 TCP，QUIC 必超时。
		opts = append(opts, tls_client.WithProxyUrl(proxy), tls_client.WithDisableHttp3())
	}
	client, err := tls_client.NewHttpClient(nil, opts...)
	if err != nil {
		return nil, fmt.Errorf("初始化 tls-client 客户端失败: %w", err)
	}
	s := &Session{client: client, Proxy: proxy}
	for _, raw := range cookieProbeHosts {
		for name, value := range cookies {
			if name != "" && value != "" {
				_ = s.SetCookieHost(raw, name, value)
			}
		}
	}
	return s, nil
}

// Close 释放底层客户端连接。
func (s *Session) Close() { s.close() }

func (s *Session) close() {
	if s.client != nil {
		s.client.CloseIdleConnections()
	}
}

// Do 发送一次请求并读完整响应；对 TLS 瞬断做两次原会话重试（实测链路级瞬断
// 第一次重试基本即恢复，且不能重建会话——会丢 oai-did/csrf）。
func (s *Session) Do(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (*Resp, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt)*1200*time.Millisecond + time.Duration(attempt)*300*time.Millisecond)
		}
		resp, err := s.doOnce(ctx, method, rawURL, headers, body)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !isTLSTransient(err) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("TLS 瞬断重试后仍失败: %w", lastErr)
}

// chromeHeaderRank 近似真实 Chrome 的请求头排列次序；未列出的自定义头
// （authorization、openai-* 等）落在 accept 之后、content-type 之前。
// 输入是 map 拿不到声明顺序，钉一个确定序比随机 map 序更接近浏览器。
var chromeHeaderRank = map[string]int{
	"cache-control": 10, "pragma": 11,
	"sec-ch-ua": 20, "sec-ch-ua-mobile": 21, "sec-ch-ua-platform": 22,
	"sec-ch-ua-arch": 23, "sec-ch-ua-bitness": 24, "sec-ch-ua-model": 25,
	"sec-ch-ua-platform-version": 26, "sec-ch-ua-full-version-list": 27, "sec-ch-ua-wow64": 28,
	"upgrade-insecure-requests": 30,
	"user-agent":                35,
	"accept":                    36,
	"content-type":              44,
	"origin":                    46,
	"sec-fetch-site":            47,
	"sec-fetch-mode":            48,
	"sec-fetch-user":            49,
	"sec-fetch-dest":            50,
	"referer":                   51,
	"accept-encoding":           52,
	"accept-language":           53,
	"cookie":                    55,
	"priority":                  56,
}

func orderedHeaderNames(headers map[string]string) []string {
	names := make([]string, 0, len(headers))
	for k, v := range headers {
		if v == "" {
			continue
		}
		names = append(names, strings.ToLower(k))
	}
	rank := func(n string) int {
		if r, ok := chromeHeaderRank[n]; ok {
			return r
		}
		return 40
	}
	sort.SliceStable(names, func(i, j int) bool {
		ri, rj := rank(names[i]), rank(names[j])
		if ri != rj {
			return ri < rj
		}
		return names[i] < names[j]
	})
	return names
}

func (s *Session) doOnce(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (*Resp, error) {
	var rd io.Reader
	if len(body) > 0 {
		rd = bytes.NewReader(body)
	}
	req, err := fhttp.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	if order := orderedHeaderNames(headers); len(order) > 0 {
		req.Header[fhttp.HeaderOrderKey] = order
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s 失败: %w", method, truncateURL(rawURL), err)
	}
	defer resp.Body.Close()
	bs, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s %s 读响应失败: %w", method, truncateURL(rawURL), err)
	}
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return &Resp{
		StatusCode: resp.StatusCode,
		Body:       bs,
		Header:     http.Header(resp.Header),
		FinalURL:   finalURL,
	}, nil
}

// Get 便捷 GET。
func (s *Session) Get(ctx context.Context, rawURL string, headers map[string]string) (*Resp, error) {
	return s.Do(ctx, http.MethodGet, rawURL, headers, nil)
}

// PostForm 便捷表单 POST。
func (s *Session) PostForm(ctx context.Context, rawURL string, headers map[string]string, form string) (*Resp, error) {
	return s.Do(ctx, http.MethodPost, rawURL, headers, []byte(form))
}

// cookie 值查询（跨候选域名，忽略 domain 细节，按名取第一个非空）。
func (s *Session) cookie(name string) string {
	for _, raw := range cookieProbeHosts {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		for _, c := range s.client.GetCookies(u) {
			if c.Name == name && c.Value != "" {
				return c.Value
			}
		}
	}
	return ""
}

func (s *Session) hasCookie(name string) bool { return s.cookie(name) != "" }

// FollowNavigation 整页导航：单次请求让库内自动跟随完整重定向链，
// 返回最终 URL 与末次响应（cookie 由会话 jar 全程维护）。
func (s *Session) FollowNavigation(ctx context.Context, start string, headers map[string]string, _ int) (string, *Resp, error) {
	resp, err := s.Get(ctx, start, headers)
	if err != nil {
		return start, nil, err
	}
	return resp.FinalURL, resp, nil
}

// RedirectHops 同 FollowNavigation（保留命名以兼容调用方）。
func (s *Session) RedirectHops(ctx context.Context, start string, headers map[string]string, _ int) (string, *Resp, error) {
	return s.FollowNavigation(ctx, start, headers, 1)
}

func copyHeaders(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func resolveLocation(base, loc string) string {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return ""
	}
	if strings.HasPrefix(loc, "http://") || strings.HasPrefix(loc, "https://") {
		return loc
	}
	u, err := url.Parse(base)
	if err != nil {
		return loc
	}
	return u.Scheme + "://" + u.Host + loc
}

func secFetchSite(current, referer string) string {
	cur, err1 := url.Parse(current)
	ref, err2 := url.Parse(referer)
	if err1 == nil && err2 == nil && cur.Host == ref.Host {
		return "same-origin"
	}
	return "cross-site"
}

func isCallbackWithCode(u string) bool {
	return strings.Contains(u, "/api/auth/callback/openai") && strings.Contains(u, "code=")
}

func truncateURL(u string) string {
	if len(u) > 160 {
		return u[:160] + "..."
	}
	return u
}

// SetCookieHost 往会话 cookie jar 预置一条 cookie（如邀请码 inviteCode，
// gojelly 注册 callback 靠它绑定邀请关系）。
func (s *Session) SetCookieHost(rawURL, name, value string) error {
	if s.client == nil {
		return fmt.Errorf("session 未初始化")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	s.client.SetCookies(u, []*fhttp.Cookie{{Name: name, Value: value}})
	return nil
}

// sessionCookies 取某 URL 会随请求发送的 cookie 列表。
func (s *Session) sessionCookies(rawURL string) []*fhttp.Cookie {
	if s.client == nil {
		return nil
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil
	}
	return s.client.GetCookies(u)
}

// GetCookiesDebug 返回某 URL 会随请求发送的 cookie 名（排查/联调用）。
func (s *Session) GetCookiesDebug(rawURL string) []string {
	cookies := s.sessionCookies(rawURL)
	names := make([]string, 0, len(cookies))
	for _, c := range cookies {
		names = append(names, c.Name)
	}
	return names
}

// GetCookieValue 按 URL+name 取 cookie 值（clico __client 等凭据导出用）。
func (s *Session) GetCookieValue(rawURL, name string) string {
	for _, c := range s.sessionCookies(rawURL) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

// GetAllCookies 返回某 URL 会发送的全部 cookie（name=value 对，导出凭据用）。
func (s *Session) GetAllCookies(rawURL string) map[string]string {
	cookies := s.sessionCookies(rawURL)
	out := make(map[string]string, len(cookies))
	for _, c := range cookies {
		out[c.Name] = c.Value
	}
	return out
}
