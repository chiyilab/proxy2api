package chatgpt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cyi-cc/vivid2api/backend/internal/browser"
)

// ChromeUA 与 chrome_151 指纹配套的 UA（指纹与 UA 不一致同样会被识别）
const ChromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"

// 对齐 image2api 已验证可用的 Web 客户端版本。生产真号+同一代理实测：
// 10817430/prod-5b8d... 会让 conversation/init 命中 404；这组返回 200。
// pow 配置数组 [6] 引用 defaultClientVersion，必须与头一致。
const (
	defaultClientVersion     = "prod-db390ebea64862bf1899c420a4c736e0cf639747"
	defaultClientBuildNumber = "7904904"
)

// Browser 一次生成/探测流程共用的 Chrome 指纹会话（internal/browser → tls-client Chrome 指纹）。
// chatgpt.com 的 Cloudflare 按 TLS/HTTP2 指纹拦截裸 net/http（403，凭据未必失效）。
type Browser struct {
	client    *browser.Client
	session   *browser.Session
	deviceID  string
	sessionID string
	proxy     string // 账号级出口代理（空 = 直连）；本会话所有请求统一走它
	traceID   string // 一轮 turn 的追踪号：prepare/conversation 共用（抓包一致）
}

// NewBrowser 直连出口。
func NewBrowser() (*Browser, error) {
	return newBrowser("")
}

// NewBrowserWithProxy 账号级代理出口：会话内全部请求（握手/生成/上传/下载/配额）
// 统一走 proxy，与 gojelly 的账号代理语义一致（导入分配、导入探测即生效）。
func NewBrowserWithProxy(proxy string) (*Browser, error) {
	return newBrowser(proxy)
}

func newBrowser(proxy string) (*Browser, error) {
	c, err := browser.NewClientBuilder().SetPreset("chrome_151").Build()
	if err != nil {
		return nil, err
	}
	// 与 Felo 共用相同指纹实现：默认 64 连接上限会卡高并发文字流，等效移除。
	s, err := browser.NewSessionBuilder(c).SetMaxConnections(4096).Build()
	if err != nil {
		c.Close()
		return nil, err
	}
	return &Browser{client: c, session: s, deviceID: newUUID(), sessionID: newUUID(), proxy: proxy}, nil
}

// newReq 统一请求入口：会话带代理时逐请求注入（browser SetProxy：指纹会话
// 共享，仅出口 IP 换）。chatgpt 全链路都从这里建请求，代理一处生效。
func (b *Browser) newReq(method, u string) (*browser.Request, error) {
	req, err := browser.NewRequest(b.session, method, u)
	if err != nil {
		return nil, err
	}
	if b.proxy != "" {
		req.SetProxy(b.proxy)
	}
	return req, nil
}

func (b *Browser) Close() {
	b.session.Close()
	b.client.Close()
}

func applyHeaders(req *browser.Request, credential string, jsonBody bool) {
	req.AddHeader("Authorization", "Bearer "+credential)
	req.AddHeader("User-Agent", ChromeUA)
	req.AddHeader("Origin", "https://chatgpt.com")
	req.AddHeader("Referer", "https://chatgpt.com/")
	if jsonBody {
		req.AddHeader("Content-Type", "application/json")
	}
}

// initConversationBody conversation/init 载荷：对齐 2026-10-17 网页端抓包
// （picture_v2 提示位 + 时区字段；conversation_id 留空表示新会话）。
func initConversationBody() map[string]any {
	return map[string]any{
		"conversation_id":         nil,
		"conversation_origin":     nil,
		"gizmo_id":                nil,
		"requested_default_model": nil,
		"system_hints":            []string{"picture_v2"},
		"timezone":                "Asia/Shanghai",
		"timezone_offset_min":     -480,
	}
}

// accountIDFromJWT 从 ChatGPT access_token JWT payload 解 chatgpt_account_id
// （auth claim: https://api.openai.com/auth.chatgpt_account_id）；解不出来留空。
func accountIDFromJWT(credential string) string {
	parts := strings.Split(credential, ".")
	if len(parts) < 2 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Auth struct {
			AccountID string `json:"chatgpt_account_id"`
		} `json:"https://api.openai.com/auth"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.Auth.AccountID
}

// fullHeaders 全套浏览器头（image2api baseHeaders 同款）：握手/prepare/生成提交用。
// extra 里的键值最后写入（覆盖同名）。
func (b *Browser) fullHeaders(req *browser.Request, credential, path string, extra map[string]string) {
	hdr := map[string]string{
		"Authorization":               "Bearer " + credential,
		"User-Agent":                  ChromeUA,
		"accept-language":             "zh-CN,zh;q=0.9,en;q=0.8,en-GB;q=0.7,en-US;q=0.6",
		"oai-client-build-number":     defaultClientBuildNumber,
		"oai-client-version":          defaultClientVersion,
		"oai-device-id":               b.deviceID,
		"oai-did":                     b.deviceID,
		"oai-language":                "zh-CN",
		"oai-session-id":              b.sessionID,
		"origin":                      "https://chatgpt.com",
		"priority":                    "u=1, i",
		"referer":                     "https://chatgpt.com/",
		"sec-ch-ua":                   `"Microsoft Edge";v="149", "Chromium";v="149", "Not)A;Brand";v="24"`,
		"sec-ch-ua-arch":              `"x86"`,
		"sec-ch-ua-bitness":           `"64"`,
		"sec-ch-ua-full-version":      "149.0.4022.69",
		"sec-ch-ua-full-version-list": `"Microsoft Edge";v="149.0.4022.69", "Chromium";v="149.0.7827.115", "Not)A;Brand";v="24.0.0.0"`,
		"sec-ch-ua-mobile":            "?0",
		"sec-ch-ua-model":             `""`,
		"sec-ch-ua-platform":          `"Windows"`,
		"sec-ch-ua-platform-version":  `"19.0.0"`,
		"sec-fetch-dest":              "empty",
		"sec-fetch-mode":              "cors",
		"sec-fetch-site":              "same-origin",
		"x-oai-mcp-form-version":      "2",
		"x-openai-target-path":        path,
		"x-openai-target-route":       path,
	}
	// chatgpt-account-id 从凭据 JWT 的 auth claim 解出（2026-10-17 抓包有这个头）
	if id := accountIDFromJWT(credential); id != "" {
		hdr["chatgpt-account-id"] = id
	}
	for k, v := range hdr {
		req.AddHeader(k, v)
	}
	for k, v := range extra {
		req.AddHeader(k, v)
	}
}

// JSON 通用 JSON 请求；非 2xx 按 chatgpt 状态语义分类报错
func (b *Browser) JSON(ctx context.Context, method, u, credential string, body any, out any) error {
	req, err := b.newReq(method, u)
	if err != nil {
		return err
	}
	applyHeaders(req, credential, body != nil)
	if body != nil {
		bs, _ := json.Marshal(body)
		req.SetBodyBytes(bs)
	}
	resp, err := req.SendWithContext(ctx)
	if err != nil {
		return err
	}
	defer resp.Close()
	if code := resp.StatusCode(); code < 200 || code >= 300 {
		return classifyStatusError(code, short(resp.String(), 200))
	}
	if out != nil {
		return json.Unmarshal(resp.Body(), out)
	}
	return nil
}

// Probe 账号凭据探测：jwt → chatgpt.com/backend-api/conversation/init；
// apikey → api.openai.com/v1/models。返回 (HTTP 状态码, 响应体, 错误)。
// 网络层错误以 err 返回，由调用方按放行策略处置。
// jwt 走 chatgpt.com：必须带全套 oai-*/sec-* 浏览器头，裸 Authorization 会被
// Cloudflare 按「非浏览器请求」直接 403（HTML 挑战页），凭据被误判失效。
// proxy 为账号级出口代理（空 = 直连）。
func Probe(ctx context.Context, credential, proxy, kind string) (int, []byte, error) {
	b, err := NewBrowserWithProxy(proxy)
	if err != nil {
		return 0, nil, err
	}
	defer b.Close()
	var req *browser.Request
	if kind == "jwt" {
		// 反爬握手与生成同款：探测曾因缺握手被 Cloudflare 判 403 拦截页，
		// 好号成批"冤死"（同窗口生成带握手却能成功）。带上 sentinel token
		// 后，探测测的才是号的死活，而不是出口的净度。
		reqs, herr := b.getChatRequirements(ctx, credential)
		if herr != nil {
			return 0, nil, fmt.Errorf("反爬握手失败: %w", herr)
		}
		const path = "/backend-api/conversation/init"
		body, _ := json.Marshal(initConversationBody())
		req, err = b.newReq("POST", "https://chatgpt.com"+path)
		if err == nil {
			req.SetBodyBytes(body)
			extra := map[string]string{
				"accept": "*/*", "content-type": "application/json",
				"openai-sentinel-chat-requirements-token": reqs.Token,
			}
			if reqs.ProofToken != "" {
				extra["openai-sentinel-proof-token"] = reqs.ProofToken
			}
			if reqs.TurnstileToken != "" {
				extra["openai-sentinel-turnstile-token"] = reqs.TurnstileToken
			}
			b.fullHeaders(req, credential, path, extra)
		}
	} else {
		req, err = b.newReq("GET", "https://api.openai.com/v1/models")
		if err == nil {
			req.AddHeader("Authorization", "Bearer "+credential)
			req.AddHeader("User-Agent", ChromeUA)
		}
	}
	if err != nil || req == nil {
		return 0, nil, fmt.Errorf("build probe request: %w", err)
	}
	resp, rerr := req.SendWithContext(ctx)
	if rerr != nil {
		return 0, nil, rerr
	}
	defer resp.Close()
	return resp.StatusCode(), resp.Body(), nil
}
