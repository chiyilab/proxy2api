package flow

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
)

// 前端生成的报文结构（照 flow2api 的 video:batchAsyncGenerateVideoText /
// frontend rpc 对齐）。这里只做纯协议：Google cookie → 建项目 → 提交 → 轮询。

const (
	flowAPIBase         = "https://flow.google.com"
	flowProjectPath     = "/projects"
	flowVideoSubmitPath = "/video:batchAsyncGenerateVideoText"
	flowUserAgent       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Safari/537.36"
)

// RotatedCookie 是服务端 Set-Cookie 轮转的原始记录（含来源 URL，
// 用于把 OSID 等域绑定 cookie 回写进 storage state）。
type RotatedCookie struct {
	Header string
	URL    string
}

// ProtoClient 用 Chrome TLS + Google cookie 直连 Flow。
type ProtoClient struct {
	http   tls_client.HttpClient
	cookie string
	email  string
	proxy  string
	// ua 必须与打码返回的 UA 一致：reCAPTCHA v3 会校验 UA，不一致直接判异常。
	ua      string
	rotated []RotatedCookie
	// jar 保存可变 cookie（PSIDTS/PSIDCC 会随响应轮转），nil 时懒加载自 c.cookie
	jar map[string]string
}

// SetUserAgent 设置本次会话使用的 UA（打码后调用）。
// TLS 指纹必须跟 UA 同版本：UA=Chrome/149 而 TLS=Chrome_144 会被 reCAPTCHA
// 判成异常（UNUSUAL_ACTIVITY），所以这里按大版本重建客户端。
func (c *ProtoClient) SetUserAgent(ua string) {
	if strings.TrimSpace(ua) == "" {
		return
	}
	c.ua = ua
	if h, err := newTLSClient(c.proxy, profileForUA(ua)); err == nil {
		c.http = h
	}
}

// cookieMap 把 cookie 头解析成 map，便于随响应轮转更新。
func (c *ProtoClient) cookieMap() map[string]string {
	if c.jar == nil {
		c.jar = map[string]string{}
		for _, part := range strings.Split(c.cookie, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if k, v, ok := strings.Cut(part, "="); ok {
				c.jar[strings.TrimSpace(k)] = v
			}
		}
	}
	return c.jar
}

// cookieHeader 把 jar 还原成 Cookie 头（按 key 排序，保持稳定）。
func (c *ProtoClient) cookieHeader() string {
	jar := c.cookieMap()
	keys := make([]string, 0, len(jar))
	for k := range jar {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+jar[k])
	}
	return strings.Join(parts, "; ")
}

// syncCookies 把响应里下发的 cookie（PSIDTS/PSIDCC/SIDCC 会轮转）合并回 jar。
// 不合并的话每次请求都带着过期快照，Flow 会一直判 UNUSUAL_ACTIVITY。
func (c *ProtoClient) syncCookies(resp *fhttp.Response) {
	if resp == nil {
		return
	}
	jar := c.cookieMap()
	changed := false
	for _, ck := range resp.Cookies() {
		if ck.Name == "" || ck.Value == "" {
			continue
		}
		if jar[ck.Name] != ck.Value {
			jar[ck.Name] = ck.Value
			changed = true
		}
	}
	if changed {
		c.cookie = c.cookieHeader()
	}
}

// profileForUA 选不超过 UA 大版本、且最接近的 tls-client 档案。
func profileForUA(ua string) profiles.ClientProfile {
	major := 0
	for _, r := range chromeMajor(ua) {
		if r < '0' || r > '9' {
			break
		}
		major = major*10 + int(r-'0')
	}
	switch {
	case major >= 150:
		return profiles.Chrome_150
	case major >= 146:
		return profiles.Chrome_146
	case major >= 144:
		return profiles.Chrome_144
	case major >= 133:
		return profiles.Chrome_133
	case major >= 131:
		return profiles.Chrome_131
	case major >= 124:
		return profiles.Chrome_124
	default:
		return profiles.Chrome_120
	}
}

func newTLSClient(proxy string, profile profiles.ClientProfile) (tls_client.HttpClient, error) {
	opts := []tls_client.HttpClientOption{
		tls_client.WithTimeoutSeconds(120),
		tls_client.WithClientProfile(profile),
	}
	if proxy != "" {
		opts = append(opts, tls_client.WithProxyUrl(proxy))
	}
	return tls_client.NewHttpClient(tls_client.NewNoopLogger(), opts...)
}

// NewProtoClient 用账号 cookie 构造协议客户端。
func NewProtoClient(cookie, email, proxy string) (*ProtoClient, error) {
	h, err := newTLSClient(proxy, profiles.Chrome_144)
	if err != nil {
		return nil, err
	}
	return &ProtoClient{http: h, cookie: cookie, email: email, proxy: proxy}, nil
}

// absorbCookies 把响应里的 Set-Cookie 合并进当前 cookie 头。
// 对齐 flow2api FlowCookieJar：bootstrap 会轮转 __Secure-*PSIDTS/NID 等，
// 后续 batchexecute 必须带新值，否则 401。
func (c *ProtoClient) absorbCookies(resp *fhttp.Response) {
	if resp == nil {
		return
	}
	setCookies := resp.Header.Values("Set-Cookie")
	if len(setCookies) == 0 {
		return
	}
	src := ""
	if resp.Request != nil && resp.Request.URL != nil {
		src = resp.Request.URL.String()
	}
	for _, raw := range setCookies {
		c.rotated = append(c.rotated, RotatedCookie{Header: raw, URL: src})
	}
	kv := map[string]string{}
	var order []string
	for _, pair := range strings.Split(c.cookie, ";") {
		pair = strings.TrimSpace(pair)
		if i := strings.IndexByte(pair, '='); i > 0 {
			if _, dup := kv[pair[:i]]; !dup {
				order = append(order, pair[:i])
			}
			kv[pair[:i]] = pair[i+1:]
		}
	}
	for _, raw := range setCookies {
		pair, _, _ := strings.Cut(raw, ";")
		pair = strings.TrimSpace(pair)
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			continue
		}
		if _, exists := kv[name]; !exists {
			order = append(order, name)
		}
		if value == "" {
			delete(kv, name)
			continue
		}
		kv[name] = value
	}
	var b strings.Builder
	for i, name := range order {
		if v, ok := kv[name]; ok {
			if i > 0 && b.Len() > 0 {
				b.WriteString("; ")
			}
			b.WriteString(name)
			b.WriteByte('=')
			b.WriteString(v)
		}
	}
	c.cookie = b.String()
}

// CookieHeader 返回合并过 Set-Cookie 的最新 cookie 头。
func (c *ProtoClient) CookieHeader() string { return c.cookie }

// RotatedCookies 返回本次会话收到的全部 Set-Cookie 记录。
func (c *ProtoClient) RotatedCookies() []RotatedCookie { return c.rotated }

func (c *ProtoClient) decorate(req *fhttp.Request) {
	req.Header.Set("Cookie", c.cookie)
	ua := c.ua
	if ua == "" {
		ua = flowUserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Origin", flowAPIBase)
	req.Header.Set("Referer", flowAPIBase+"/")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Content-Type", "application/json")
	// 浏览器特征：Chrome 一定会带 client hints，缺了 reCAPTCHA 直接判低分（网页能出、API 不能出就是差这些）
	major := chromeMajor(ua)
	req.Header.Set("sec-ch-ua", `"Chromium";v="`+major+`", "Google Chrome";v="`+major+`", "Not?A_Brand";v="24"`)
	req.Header.Set("sec-ch-ua-mobile", "?0")
	req.Header.Set("sec-ch-ua-platform", `"Windows"`)
	req.Header.Set("x-goog-authuser", "0")
	req.Header.Set("x-same-domain", "1")
}

// chromeMajor 从 UA 取 Chrome 大版本（client hints 必须与 UA 一致，否则指纹矛盾）。
func chromeMajor(ua string) string {
	if i := strings.Index(ua, "Chrome/"); i >= 0 {
		rest := ua[i+len("Chrome/"):]
		for j, r := range rest {
			if r < '0' || r > '9' {
				return rest[:j]
			}
		}
	}
	return "144"
}

// CheckSession 用 /projects 校验 cookie 是否还被 Flow 接受。
func (c *ProtoClient) CheckSession(ctx context.Context) (int, string, error) {
	req, err := fhttp.NewRequestWithContext(ctx, fhttp.MethodGet, flowAPIBase+flowProjectPath, nil)
	if err != nil {
		return 0, "", err
	}
	c.decorate(req)
	resp, err := c.doWithCookies(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, string(raw), nil
}

func buildTextInput(prompt string) map[string]any {
	return map[string]any{"structuredPrompt": map[string]any{
		"parts": []map[string]any{{"text": prompt}},
	}}
}

func buildMediaContext(batchID string) map[string]any {
	return map[string]any{
		"batchId":                batchID,
		"audioFailurePreference": "BLOCK_SILENCED_VIDEOS",
	}
}

// BuildVideoBody 组装 video:batchAsyncGenerateVideoText 的请求体。
func BuildVideoBody(projectID, prompt, modelKey, aspect, recaptcha, sessionID, batchID string) map[string]any {
	return map[string]any{
		"mediaGenerationContext": buildMediaContext(batchID),
		"clientContext": map[string]any{
			"recaptchaContext": map[string]any{
				"token":           recaptcha,
				"applicationType": "RECAPTCHA_APPLICATION_TYPE_WEB",
			},
			"sessionId":       sessionID,
			"projectId":       projectID,
			"tool":            "PINHOLE",
			"userPaygateTier": "PAYGATE_TIER_ONE",
		},
		"requests": []map[string]any{{
			"aspectRatio":   aspect,
			"seed":          12345,
			"textInput":     buildTextInput(prompt),
			"videoModelKey": modelKey,
			"metadata":      map[string]any{},
		}},
		"useV2ModelConfig": true,
	}
}

// SubmitVideoText 直接提交一次文生视频，返回原始响应（用于对齐调试）。
func (c *ProtoClient) SubmitVideoText(ctx context.Context, body map[string]any) (int, string, error) {
	buf, _ := json.Marshal(body)
	req, err := fhttp.NewRequestWithContext(ctx, fhttp.MethodPost, flowAPIBase+flowVideoSubmitPath, bytes.NewReader(buf))
	if err != nil {
		return 0, "", err
	}
	c.decorate(req)
	req.Header.Set("x-goog-api-key", "AIzaSyBGb5fGAyC-pRcRU6MUHb__b_vKha71HRE")
	resp, err := c.doWithCookies(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	return resp.StatusCode, string(raw), nil
}

// NewBatchID 生成随机 UUIDv4（上游每次请求都用真随机 uuid，重复值会被风控）。
func NewBatchID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		now := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(now >> (i % 8 * 8))
		}
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

var _ = strings.TrimSpace

// doWithCookies 发请求并把响应下发的 cookie 合并回 jar（PSIDTS 会轮转）。
func (c *ProtoClient) doWithCookies(req *fhttp.Request) (*fhttp.Response, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	c.syncCookies(resp)
	return resp, nil
}
