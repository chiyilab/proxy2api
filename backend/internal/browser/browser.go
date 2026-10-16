// Package browser 是所有上游渠道的浏览器指纹 HTTP 层。
//
// 底层为 tls-client（bogdanfinn/tls-client，uTLS Chrome 指纹），对外提供统一的
// Client → Session（独立 Cookie Jar）→ Request
// （逐请求代理/头/体，SendWithContext 一次性读体，SendStreamingWithContext
// 流式返回供 SSE/大文件下载）。
//
// 注意点：
//   - Session 按账号分桶复用（Cookie Jar 互不污染），同一 Session 下按代理
//     URL 再分 HttpClient——tls-client 的代理挂在 client 上而非逐请求。
//   - SetMaxConnections 仅为兼容旧调用签名保留，tls-client 无需该配置。
//   - socks5 代理可用：tls-client 的 SOCKS5 走 TCP CONNECT，不依赖住宅网关
//     通常不转发的 UDP ASSOCIATE。
package browser

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
)

// 指纹预设名映射：兼容已有配置中的预设名（chrome_151 等），未知名回落到
// 最新 Chrome 指纹——TLS 栈版本与 UA 版本不逐位对齐不影响识别（JA3 不含版本）。
const defaultPreset = "chrome_152"

// chromeUA 与 Chrome_152 指纹配套的桌面 UA。tls-client 不自动附带浏览器
// 默认头——不显式设 User-Agent 的请求会以 "Go-http-client/2.0" 出网，等于把
// 自己挂到 WAF 脸上；调用方未设 UA 时统一补这个。
const chromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"

func profileFor(preset string) profiles.ClientProfile {
	name := strings.ToLower(strings.TrimSpace(preset))
	if name == "" || name == "chrome_151" {
		name = defaultPreset
	}
	if p, ok := profiles.MappedTLSClients[name]; ok {
		return p
	}
	return profiles.MappedTLSClients[defaultPreset]
}

// Client 是指纹配置持有者（预设 + 总超时）。本身不持连接。
type Client struct {
	profile profiles.ClientProfile
	timeout time.Duration
}

type ClientBuilder struct {
	preset    string
	timeoutMs int
}

func NewClientBuilder() *ClientBuilder { return &ClientBuilder{preset: defaultPreset} }

func (b *ClientBuilder) SetPreset(name string) *ClientBuilder {
	b.preset = name
	return b
}

// SetTimeoutTotal 设置请求总超时，单位毫秒。
func (b *ClientBuilder) SetTimeoutTotal(ms int) *ClientBuilder {
	b.timeoutMs = ms
	return b
}

func (b *ClientBuilder) Build() (*Client, error) {
	return &Client{profile: profileFor(b.preset), timeout: time.Duration(b.timeoutMs) * time.Millisecond}, nil
}

// Close 释放客户端配置（底层连接挂在各 Session 上）。
func (c *Client) Close() {}

type SessionBuilder struct {
	client *Client
}

func NewSessionBuilder(c *Client) *SessionBuilder { return &SessionBuilder{client: c} }

// SetMaxConnections 兼容签名：tls-client 无连接上限配置，忽略。
func (b *SessionBuilder) SetMaxConnections(_ int) *SessionBuilder { return b }

func (b *SessionBuilder) Build() (*Session, error) {
	return &Session{client: b.client, byProxy: map[string]tls_client.HttpClient{}}, nil
}

// Session 一个账号的指纹会话：共享 Cookie Jar，按代理 URL 缓存底层 client。
type Session struct {
	client  *Client
	jar     tls_client.CookieJar
	jarOnce sync.Once
	mu      sync.Mutex
	byProxy map[string]tls_client.HttpClient
}

func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.byProxy {
		c.CloseIdleConnections()
	}
	s.byProxy = map[string]tls_client.HttpClient{}
}

// clientFor 取该代理出口的底层 client；空代理直连。
func (s *Session) clientFor(proxy string) (tls_client.HttpClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.byProxy[proxy]; ok {
		return c, nil
	}
	s.jarOnce.Do(func() { s.jar = tls_client.NewCookieJar() })
	opts := []tls_client.HttpClientOption{
		tls_client.WithClientProfile(s.client.profile),
		tls_client.WithCookieJar(s.jar),
		tls_client.WithCatchPanics(),
	}
	if s.client.timeout > 0 {
		opts = append(opts, tls_client.WithTimeoutMilliseconds(int(s.client.timeout.Milliseconds())))
	}
	if proxy != "" {
		opts = append(opts, tls_client.WithProxyUrl(proxy))
	}
	c, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), opts...)
	if err != nil {
		return nil, err
	}
	s.byProxy[proxy] = c
	return c, nil
}

// Request 单个请求：方法与目标在构造时定，头/体/代理按需注入。
type Request struct {
	session *Session
	method  string
	rawURL  string
	header  http.Header
	body    []byte
	proxy   string
}

func NewRequest(s *Session, method, rawURL string) (*Request, error) {
	if _, err := fhttp.NewRequest(method, rawURL, nil); err != nil {
		return nil, err
	}
	return &Request{session: s, method: method, rawURL: rawURL, header: http.Header{}}, nil
}

func (r *Request) SetProxy(proxy string) { r.proxy = proxy }

func (r *Request) AddHeader(name, value string) { r.header.Add(name, value) }

func (r *Request) SetBodyBytes(b []byte) { r.body = b }

// build 构造 fhttp 请求。Cookie 头显式传入时优先，与 Jar 中已存的并行不悖
// （上游全靠显式 Cookie；Jar 只承接滑动续期场景）。
func (r *Request) build(ctx context.Context) (*fhttp.Request, error) {
	req, err := fhttp.NewRequestWithContext(ctx, r.method, r.rawURL, bytes.NewReader(r.body))
	if err != nil {
		return nil, err
	}
	for k, vs := range r.header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", chromeUA)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "*/*")
	}
	return req, nil
}

// Response 一次性响应：体已完整读入内存。
type Response struct {
	status int
	header http.Header
	body   []byte
}

func (r *Response) StatusCode() int      { return r.status }
func (r *Response) Headers() http.Header { return r.header }
func (r *Response) Body() []byte         { return r.body }
func (r *Response) String() string       { return string(r.body) }
func (r *Response) Close() error         { return nil }

func (r *Request) SendWithContext(ctx context.Context) (*Response, error) {
	stream, err := r.SendStreamingWithContext(ctx)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	body, err := io.ReadAll(stream)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	return &Response{status: stream.resp.StatusCode, header: stream.header, body: body}, nil
}

// StreamingResponse 流式响应：实现 io.ReadCloser，供 SSE 与大文件下载逐块读。
type StreamingResponse struct {
	resp   *fhttp.Response
	header http.Header
}

func (s *StreamingResponse) Read(p []byte) (int, error) { return s.resp.Body.Read(p) }
func (s *StreamingResponse) Close() error               { return s.resp.Body.Close() }
func (s *StreamingResponse) StatusCode() int            { return s.resp.StatusCode }
func (s *StreamingResponse) Headers() http.Header       { return s.header }
func (s *StreamingResponse) Header(name string) string  { return s.header.Get(name) }

func (r *Request) SendStreamingWithContext(ctx context.Context) (*StreamingResponse, error) {
	cli, err := r.session.clientFor(r.proxy)
	if err != nil {
		return nil, fmt.Errorf("tls client: %w", err)
	}
	req, err := r.build(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	return &StreamingResponse{resp: resp, header: http.Header(resp.Header)}, nil
}
