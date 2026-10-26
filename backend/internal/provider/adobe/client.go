package adobe

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/url"
	"os"
	"strings"
	"time"

	http "github.com/bogdanfinn/fhttp"
	tlsclient "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
)

const (
	submitURL = "https://firefly-3p.ff.adobe.io/v2/3p-images/generate-async"
	// clioImagingURL 是真实 Firefly App 的原生生成端点——截获的官方 200 请求
	// 证实它不带 x-arp-session-id、不带 x-nonce,只要 Bearer + x-api-key。
	// 3p partner 通道整体 408 期间这是唯一能出图的通道。
	clioImagingURL  = "https://firefly-clio-imaging.adobe.io/v2/images/generate-async"
	image5SubmitURL = "https://image-v5.ff.adobe.io/v1/images/generate-async"
	uploadURL       = "https://firefly-3p.ff.adobe.io/v2/storage/image"
	creditsURL      = "https://firefly.adobe.io/v1/credits/balance"
	creditsAPIKey   = "SunbreakWebUI1"
)

var (
	ErrAuth              = errors.New("adobe auth failed")
	ErrQuotaExhausted    = errors.New("adobe quota exhausted")
	ErrTemporaryUpstream = errors.New("adobe upstream temporary error")
	ErrDeadUpstream      = errors.New("adobe upstream fatal error")
	ErrRateLimited       = errors.New("adobe rate limited")
	// ErrContentRejected 内容审核拒绝（451 *_unsafe / reference_image_privacy_error）。
	// 是请求的问题不是号的问题——不罚号、不换号、直接透传。
	ErrContentRejected = errors.New("adobe content rejected")
	// ErrNotEntitled 403 user_not_entitled：账号没有 Firefly 权益，刷新 cookie
	// 也救不回来，直接判死。包着 ErrAuth 所以按 auth 类处理仍生效。
	ErrNotEntitled = fmt.Errorf("%w: user not entitled", ErrAuth)
	// ErrSession408 提交返回 HTTP 408：sherlock 风控把这条 ARP 会话读成死会话。
	// 账号本身可能没问题——调用方必须丢弃当前 ARP 会话、新铸一个再试；
	// 连续 N 个新铸会话都 408 才判死号。
	ErrSession408 = errors.New("adobe arp session rejected (408)")
)

// isContentRejection 判定内容审核拒绝而非上游/账号故障。
func isContentRejection(status int, body string) bool {
	if status != 451 {
		return false
	}
	return strings.Contains(body, "unsafe") || strings.Contains(body, "privacy_error")
}

// isClassifierGlitch 判定 Adobe 媒体审核后端读不到刚上传素材的瞬时故障
// （重放同一请求即成功），不能算账号的锅。
func isClassifierGlitch(status int, body string) bool {
	if status != 400 {
		return false
	}
	return strings.Contains(body, "media_classification_client_error") ||
		strings.Contains(body, "classification API returned")
}

var profileURLs = []string{
	"https://ims-na1.adobelogin.com/ims/profile/v1",
	"https://adobeid-na1.services.adobe.com/ims/profile/v1",
}

type Client struct {
	apiKey string
	proxy  string
}

func NewClient(apiKey, proxy string) *Client {
	return &Client{
		apiKey: defaultString(apiKey, clioClientID),
		proxy:  strings.TrimSpace(proxy),
	}
}

// arpSessionID 选择本次提交的 x-arp-session-id：优先调用方传入的 VM 新铸值
// （携带真实 Arkose 段），没有时退回按 token 稳定的合成形态。
// 注意：传入的 ARP 必须**原样**提交。之前这里会无条件改写 ftr 时间戳并重排
// JSON 字段，等于篡改了会话签名（pow 与时间戳是一体的），这是 3p 判 408 的
// 一个来源。缓存/合成的值才需要刷新。
func (c *Client) arpSessionID(token, arp string) string {
	if strings.TrimSpace(arp) != "" {
		return arp
	}
	if id := arpIdentity(token); strings.TrimSpace(id.arp) != "" {
		return refreshARPTimestamp(id.arp)
	}
	return buildARPSessionID(token)
}

func (c *Client) SetProxy(proxy string) {
	c.proxy = strings.TrimSpace(proxy)
}

// newUUID:x-request-id 的 uuid v4(浏览器侧由 crypto.randomUUID 产出)。
func newUUID() string {
	var b [16]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (c *Client) ExchangeCookie(ctx context.Context, cookie string) (*CookieExchangeResult, error) {
	sess, err := c.newDirectTLSClient()
	if err != nil {
		return nil, err
	}
	return exchangeCookieWithTLSClient(ctx, sess, cookie)
}

// uploadMaxRetries 瞬时上传失败（传输层/429/451/5xx）换连接原地重试次数。
const uploadMaxRetries = 5

// UploadImage 上传参考图拿 blob id。瞬时失败原地重试 uploadMaxRetries 次；
// 参考图上传走本机 IP（同 image2api 行为）。
func (c *Client) UploadImage(ctx context.Context, token string, content []byte, contentType string) (string, error) {
	return c.UploadImageWithCookie(ctx, token, "", content, contentType)
}

// UploadImageWithCookie 同 UploadImage,携带提交 Cookie(账号会话 + ARP 会话
// 的 forter 设备 cookie)——服务端按 cookie 校验 ARP 会话归属。
func (c *Client) UploadImageWithCookie(ctx context.Context, token, cookie string, content []byte, contentType string) (string, error) {
	body, err, retryable := c.uploadImageOnce(ctx, token, cookie, content, contentType)
	for attempt := 0; err != nil && retryable && attempt < uploadMaxRetries && ctx.Err() == nil; attempt++ {
		body, err, retryable = c.uploadImageOnce(ctx, token, cookie, content, contentType)
	}
	if err != nil {
		return "", err
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("adobe upload bad response: %w (%s)", err, clip(body, 300))
	}
	if id := blobIDFromUploadPayload(payload); id != "" {
		return id, nil
	}
	return "", fmt.Errorf("adobe upload missing blob id: %s", clip(body, 300))
}

// blobIDFromUploadPayload 从 storage 响应里挖 blob id。
func blobIDFromUploadPayload(payload map[string]any) string {
	if id := strings.TrimSpace(stringValue(payload["id"])); id != "" {
		return id
	}
	for _, key := range []string{"images", "videos", "audios", "audio", "assets", "files"} {
		items, ok := payload[key].([]any)
		if !ok || len(items) == 0 {
			continue
		}
		first, ok := items[0].(map[string]any)
		if !ok {
			continue
		}
		if id := strings.TrimSpace(stringValue(first["id"])); id != "" {
			return id
		}
	}
	return ""
}

func (c *Client) uploadImageOnce(ctx context.Context, token, cookie string, content []byte, contentType string) ([]byte, error, bool) {
	sess, err := c.newDirectTLSClient()
	if err != nil {
		return nil, err, false
	}

	req, err := http.NewRequest(http.MethodPost, uploadURL, bytes.NewReader(content))
	if err != nil {
		return nil, err, false
	}
	req = req.WithContext(ctx)
	req.Header = http.Header{
		"authorization": {"Bearer " + strings.TrimSpace(token)},
		"x-api-key":     {c.apiKey},
		"content-type":  {defaultString(contentType, "image/png")},
		"accept":        {"*/*"},
		"user-agent":    {sess.fp.userAgent},
		http.HeaderOrderKey: {
			"authorization",
			"x-api-key",
			"content-type",
			"accept",
			"cookie",
			"user-agent",
		},
	}
	if cookie = strings.TrimSpace(cookie); cookie != "" {
		req.Header.Set("cookie", cookie)
	}

	resp, err := sess.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("adobe upload request: %w", err), true
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err, true
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, fmt.Errorf("%w (upload %d %s: %s)", ErrAuth, resp.StatusCode, resp.Header.Get("x-access-error"), clip(body, 300)), false
	}
	if resp.StatusCode == 429 {
		return nil, fmt.Errorf("%w (upload %d): %s", ErrRateLimited, resp.StatusCode, clip(body, 300)), false
	}
	if resp.StatusCode == 451 || resp.StatusCode >= 500 {
		return nil, fmt.Errorf("adobe upload failed: %d %s", resp.StatusCode, clip(body, 300)), true
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("adobe upload failed: %d %s", resp.StatusCode, clip(body, 300)), false
	}
	return body, nil, true
}

// GenerateImage 提交 → 轮询 → 下载。arp 由调用方按账号注入（VM 新铸的
// sherlockToken）；提交走代理，轮询/下载走本机。返回图片字节 + meta。
func (c *Client) GenerateImage(ctx context.Context, token, arp, cookie, modelID, prompt, aspectRatio, resolution string, blobIDs []string, downloadResult bool) ([]byte, map[string]any, error) {
	// 有该账号的热 ARP（浏览器扩展推上来的 arp+nonce）就直接用：实测一条
	// 活会话能出任意多张图，比 VM 合成的可靠得多。
	if sArp, _ := SharedARPForToken(token); sArp != "" {
		arp = sArp
	}
	submitSess, err := c.newTLSClient()
	if err != nil {
		return nil, nil, err
	}
	pollSess, err := c.newDirectTLSClient()
	if err != nil {
		return nil, nil, err
	}

	// clio-imaging 直连:firefly-image-3/4 等原生模型不需要 arp/nonce——
	// 真实 App 同形态直连 200,且不需要先铸 sherlock 会话,省 40s 暖机。
	if isClioModel(modelID) {
		return c.generateClio(ctx, submitSess, pollSess, token, cookie, clioModelVersion(modelID), prompt, aspectRatio, resolution)
	}

	// 3p partner 通道可用性抖动:gpt-image 系先试 3p(真 2.5 出图),
	// 408(system under load,Adobe↔OpenAI 侧故障)时落 clio/image5 兜底。
	// 要永久关掉 3p:把 disable3P 改 true。
	const disable3P = false
	if disable3P && !strings.HasPrefix(modelID, "firefly-image") {
		// 先试 clio image3(免 arp、最快);不行再 image5(需要 arp 但纯 VM 能铸)。
		if data, meta, cerr := c.generateClio(ctx, submitSess, pollSess, token, cookie, "image3_fast", prompt, aspectRatio, resolution); cerr == nil {
			if meta == nil {
				meta = map[string]any{}
			}
			meta["fallback"] = "firefly-image-3"
			meta["requested_model"] = modelID
			meta["reason"] = "3p-disabled"
			return data, meta, nil
		}
		modelID = "firefly-image-5" // 复用 image5 通道继续往下走
	}

	var lastBody []byte
	var lastErr error
	// Firefly Image 5 原生通道：独立 host + 独立 schema(modelVersion="image5",
	// resolutionLevel,顶层 aspectRatio)。3p 授权受限的账号它照样工作。
	endpoint := submitURL
	var candidates []map[string]any
	if modelID == "firefly-image-5" {
		endpoint = image5SubmitURL
		candidates = []map[string]any{buildImage5Payload(prompt, aspectRatio, resolution, blobIDs)}
	} else {
		candidates = BuildImagePayloadCandidates(modelID, prompt, aspectRatio, resolution, blobIDs)
	}
	for _, payload := range candidates {
		respBody, pollURL, err := c.submitImage(ctx, submitSess, token, arp, cookie, prompt, endpoint, payload)
		if err == nil {
			meta, data, pollErr := c.pollImage(ctx, pollSess, token, pollURL, downloadResult)
			if pollErr != nil {
				return nil, nil, pollErr
			}
			return data, meta, nil
		}
		lastBody = respBody
		lastErr = err
		if errors.Is(err, ErrAuth) || errors.Is(err, ErrQuotaExhausted) ||
			errors.Is(err, ErrContentRejected) || errors.Is(err, ErrSession408) {
			break
		}
	}
	// clio-imaging 原生通道兜底:真实 App 的 200 路径,不带 arp/nonce。
	// 3p 408 时先试它——无需 sherlock 会话,token+payload 即可。
	if os.Getenv("ADOBE_NO_FALLBACK") == "" && !isClioModel(modelID) && errors.Is(lastErr, ErrSession408) {
		if data, meta, cerr := c.generateClio(ctx, submitSess, pollSess, token, cookie, "image3_fast", prompt, aspectRatio, resolution); cerr == nil {
			if meta == nil {
				meta = map[string]any{}
			}
			meta["fallback"] = "firefly-image-3"
			meta["requested_model"] = modelID
			return data, meta, nil
		}
	}
	// 3p 通道 408(system under load)是 Adobe partner 网关侧故障——实测真浏览器、
	// a4 评级、多 IP、多账号全部同样 408,而 image5 原生通道同会话同 arp 正常出图。
	// 降级 image5 兜底,meta 里标记 fallback 供调用方感知。
	if os.Getenv("ADOBE_NO_FALLBACK") == "" && modelID != "firefly-image-5" && errors.Is(lastErr, ErrSession408) {
		payload := buildImage5Payload(prompt, aspectRatio, resolution, blobIDs)
		respBody, pollURL, err := c.submitImage(ctx, submitSess, token, arp, cookie, prompt, image5SubmitURL, payload)
		if err == nil {
			meta, data, pollErr := c.pollImage(ctx, pollSess, token, pollURL, downloadResult)
			if pollErr != nil {
				return nil, nil, pollErr
			}
			if meta == nil {
				meta = map[string]any{}
			}
			meta["fallback"] = "firefly-image-5"
			meta["requested_model"] = modelID
			return data, meta, nil
		}
		if !errors.Is(err, ErrSession408) {
			lastErr = err
			lastBody = respBody
		}
	}
	if errors.Is(lastErr, ErrContentRejected) {
		return nil, nil, fmt.Errorf("%w: adobe submit: %s", ErrContentRejected, submitDetail(lastErr, lastBody))
	}
	if errors.Is(lastErr, ErrDeadUpstream) {
		return nil, nil, fmt.Errorf("%w: adobe submit: %s", ErrDeadUpstream, submitDetail(lastErr, lastBody))
	}
	if errors.Is(lastErr, ErrTemporaryUpstream) {
		return nil, nil, fmt.Errorf("%w: adobe submit: %s", ErrTemporaryUpstream, submitDetail(lastErr, lastBody))
	}
	return nil, nil, fmt.Errorf("adobe submit failed: %s", submitDetail(lastErr, lastBody))
}

// submitDetail 拼接上游细节：优先响应体，空响应体（传输层错误）退回内层错误文本。
func submitDetail(err error, body []byte) string {
	if s := clip(body, 300); strings.TrimSpace(s) != "" {
		return s
	}
	if err != nil {
		return err.Error()
	}
	return "(empty response)"
}

func (c *Client) FetchAccountProfile(ctx context.Context, token string) (map[string]any, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return map[string]any{}, nil
	}
	sess, err := c.newDirectTLSClient()
	if err != nil {
		return nil, err
	}

	for _, rawURL := range profileURLs {
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req = req.WithContext(ctx)
		req.Header = http.Header{
			"authorization": {"Bearer " + token},
			"accept":        {"application/json"},
			"user-agent":    {sess.fp.userAgent},
			http.HeaderOrderKey: {
				"authorization",
				"accept",
				"user-agent",
			},
		}

		resp, err := sess.client.Do(req)
		if err != nil {
			continue
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil || resp.StatusCode != 200 {
			continue
		}

		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			continue
		}
		email := strings.TrimSpace(stringValue(payload["email"]))
		displayName := strings.TrimSpace(stringValue(payload["displayName"]))
		if displayName == "" {
			displayName = strings.TrimSpace(stringValue(payload["name"]))
		}
		if displayName == "" {
			displayName = strings.TrimSpace(stringValue(payload["fullName"]))
		}
		userID := strings.TrimSpace(stringValue(payload["userId"]))
		if userID == "" {
			userID = strings.TrimSpace(stringValue(payload["authId"]))
		}
		if email != "" || displayName != "" || userID != "" {
			return map[string]any{
				"email":        emptyStringNil(email),
				"display_name": emptyStringNil(displayName),
				"user_id":      emptyStringNil(userID),
			}, nil
		}
	}

	return map[string]any{}, nil
}

func (c *Client) FetchCreditsBalance(ctx context.Context, token string) (map[string]any, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return map[string]any{
			"remaining": nil, "used": nil, "total": nil,
			"available_until": nil, "unknown": true, "error": "empty token",
		}, nil
	}

	accountID := ExtractAccountID(token)
	if accountID == "" {
		return map[string]any{
			"remaining": nil, "used": nil, "total": nil,
			"available_until": nil, "unknown": true, "error": "no account id",
		}, nil
	}

	sess, err := c.newTLSClient()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, creditsURL, nil)
	if err != nil {
		return nil, err
	}
	req = req.WithContext(ctx)
	req.Header = http.Header{
		"authorization": {"Bearer " + token},
		"x-api-key":     {creditsAPIKey},
		"x-account-id":  {accountID},
		"accept":        {"application/json"},
		"content-type":  {"application/json"},
		"user-agent":    {sess.fp.userAgent},
		http.HeaderOrderKey: {
			"authorization",
			"x-api-key",
			"x-account-id",
			"accept",
			"content-type",
			"user-agent",
		},
	}

	resp, err := sess.client.Do(req)
	if err != nil {
		return map[string]any{
			"remaining": nil, "used": nil, "total": nil,
			"available_until": nil, "unknown": true, "error": "network: " + err.Error(),
		}, nil
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 401 {
		return nil, ErrAuth
	}
	if resp.StatusCode != 200 {
		return map[string]any{
			"remaining": nil, "used": nil, "total": nil,
			"available_until": nil, "unknown": true,
			"error": fmt.Sprintf("http %d: %s", resp.StatusCode, clip(body, 160)),
		}, nil
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return map[string]any{
			"remaining": nil, "used": nil, "total": nil,
			"available_until": nil, "unknown": true, "error": "non-json",
		}, nil
	}

	totalInfo, _ := payload["total"].(map[string]any)
	quota, _ := totalInfo["quota"].(map[string]any)
	return map[string]any{
		"remaining":       intOrNil(quota["available"]),
		"used":            intOrNil(quota["used"]),
		"total":           intOrNil(quota["total"]),
		"available_until": emptyStringNil(strings.TrimSpace(stringValue(totalInfo["availableUntil"]))),
		"plan":            strings.TrimSpace(stringValue(totalInfo["planCap"])),
		"unknown":         false,
		"error":           nil,
	}, nil
}

func (c *Client) submitImage(ctx context.Context, sess *tlsSession, token, arp, cookie, prompt, endpoint string, payload map[string]any) ([]byte, string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req = req.WithContext(ctx)
	// 通道按 token 的 client_id 选:clio → firefly.adobe.com 头;
	// projectx → new.express.adobe.com 头。x-api-key 与 token 同族。
	submitKey, submitOrigin := c.apiKey, "https://firefly.adobe.com"
	if decodeJWTPayload(token)["client_id"] == clientID {
		submitKey, submitOrigin = clientID, "https://new.express.adobe.com"
	}
	req.Header = http.Header{
		"authorization":    {"Bearer " + strings.TrimSpace(token)},
		"x-api-key":        {submitKey},
		"x-arp-session-id": {c.arpSessionID(token, arp)},
		"content-type":     {"application/json"},
		"accept":           {"*/*"},
		"accept-language":  {acceptLang()},
		"origin":           {submitOrigin},
		"priority":         {"u=1, i"},
		"referer":          {submitOrigin + "/"},
		"sec-fetch-dest":   {"empty"},
		"sec-fetch-mode":   {"cors"},
		"sec-fetch-site":   {"cross-site"},
		"user-agent":       {sess.fp.userAgent},
		http.HeaderOrderKey: {
			// 与真实浏览器线上字母序一致
			"accept",
			"accept-language",
			"authorization",
			"content-type",
			"cookie",
			"origin",
			"priority",
			"referer",
			"sec-fetch-dest",
			"sec-fetch-mode",
			"sec-fetch-site",
			"user-agent",
			"x-api-key",
			"x-arp-session-id",
			"x-nonce",
		},
	}
	if cookie = strings.TrimSpace(cookie); cookie != "" {
		req.Header.Set("cookie", cookie)
	}
	// Chromium/Edge 指纹才带 client hints；与 UA 保持一致。
	if sess.fp.secCHUA != "" {
		req.Header.Set("sec-ch-ua", sess.fp.secCHUA)
		req.Header.Set("sec-ch-ua-mobile", "?0")
		req.Header.Set("sec-ch-ua-platform", sess.fp.platform)
	}
	if nonce := SharedARPNonce(arp); nonce != "" {
		req.Header.Set("x-nonce", nonce)
	} else if nonce := buildSubmitNonce(token, prompt); nonce != "" {
		req.Header.Set("x-nonce", nonce)
	}

	resp, err := sess.client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrTemporaryUpstream, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	// 408 单独出列：sherlock 风控把这条 ARP 会话判死。换 ARP 会话再试才有意义，
	// 走通用非 200 分支会被当成普通拒绝。
	if resp.StatusCode == 408 {
		return respBody, "", fmt.Errorf("%w: %s", ErrSession408, clip(respBody, 300))
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		accessErr := resp.Header.Get("x-access-error")
		if strings.EqualFold(accessErr, "taste_exhausted") {
			return respBody, "", ErrQuotaExhausted
		}
		if strings.EqualFold(accessErr, "user_not_entitled") {
			return respBody, "", fmt.Errorf("%w (submit %d %s: %s)", ErrNotEntitled, resp.StatusCode, accessErr, clip(respBody, 300))
		}
		return respBody, "", fmt.Errorf("%w (submit %d %s: %s)", ErrAuth, resp.StatusCode, accessErr, clip(respBody, 300))
	}
	if b := string(respBody); strings.Contains(b, "system under load") || strings.Contains(b, "timeout_error") {
		return respBody, "", ErrTemporaryUpstream
	}
	if isContentRejection(resp.StatusCode, string(respBody)) {
		return respBody, "", ErrContentRejected
	}
	if resp.StatusCode == 429 || resp.StatusCode == 451 || resp.StatusCode >= 500 {
		return respBody, "", fmt.Errorf("%w (submit %d: %s)", ErrDeadUpstream, resp.StatusCode, clip(respBody, 300))
	}
	if resp.StatusCode != 200 {
		return respBody, "", fmt.Errorf("submit rejected: %d %s", resp.StatusCode, clip(respBody, 300))
	}

	var payloadResp map[string]any
	if err := json.Unmarshal(respBody, &payloadResp); err != nil {
		return respBody, "", err
	}
	if override := strings.TrimSpace(resp.Header.Get("x-override-status-link")); override != "" {
		return respBody, normalizePollURL(override), nil
	}
	if links, ok := payloadResp["links"].(map[string]any); ok {
		if result, ok := links["result"].(map[string]any); ok {
			if href := strings.TrimSpace(stringValue(result["href"])); href != "" {
				return respBody, normalizePollURL(href), nil
			}
		}
		if href := strings.TrimSpace(stringValue(links["result"])); href != "" {
			return respBody, normalizePollURL(href), nil
		}
	}
	return respBody, "", errors.New("submit ok but no poll url")
}

// isClioModel:clio-imaging 直连通道承载的原生模型(vivid modelID)。
// 官方 App 确认 image3_fast 可用;id@ver 语法可直传任意 modelVersion。
func isClioModel(modelID string) bool {
	return strings.HasPrefix(strings.TrimSpace(modelID), "clio")
}

// clioModelVersion vivid modelID → clio modelVersion。
// firefly-image-3 → image3_fast;firefly-image-4 → image4;
// clio@<ver> 直传(如 clio@image4_ultra)。
func clioModelVersion(modelID string) string {
	v := strings.TrimSpace(modelID)
	if i := strings.IndexByte(v, '@'); i > 0 {
		return v[i+1:]
	}
	switch v {
	case "clio-image-3", "firefly-image-3":
		return "image3_fast"
	case "clio-image-4", "firefly-image-4":
		return "image4"
	default:
		return "image3_fast"
	}
}

// buildClioPayload 照真实 App 截获的报文组装——无 modelId/modelSpecificPayload,
// seeds 4 个一组(每张图一个)。detailLevel:"preview" 是全账号通用保底档(512px),
// "full" 出完整分辨率但按模型/账号权限可能被拒——先试 full,401/422 降 preview。
func buildClioPayload(modelVersion, prompt, aspectRatio, resolution string) map[string]any {
	size := getSize(gptImageSize, strings.ToUpper(defaultString(resolution, "2K")), defaultString(aspectRatio, "1:1"), "1:1")
	seeds := []int{rand.Intn(999999), rand.Intn(999999), rand.Intn(999999), rand.Intn(999999)}
	return map[string]any{
		"prompt":          prompt,
		"seeds":           seeds,
		"size":            map[string]int{"width": size[0], "height": size[1]},
		"visualIntensity": 6,
		"locale":          "en-US",
		"detailLevel":     "preview",
		"modelVersion":    modelVersion,
		"output":          map[string]any{"storeInputs": true},
	}
}

// generateClio 走 firefly-clio-imaging 直连:真实 App 形态,无 arp/nonce。
// 先试 detailLevel=full(完整分辨率),被拒降级 preview。
func (c *Client) generateClio(ctx context.Context, submitSess, pollSess *tlsSession, token, cookie, modelVersion, prompt, aspectRatio, resolution string) ([]byte, map[string]any, error) {
	payload := buildClioPayload(modelVersion, prompt, aspectRatio, resolution)
	payload["detailLevel"] = "full"
	data, meta, err := c.submitClio(ctx, submitSess, pollSess, token, cookie, payload)
	if err != nil && (errors.Is(err, ErrAuth) || strings.Contains(err.Error(), "validation_error") || strings.Contains(err.Error(), "detail")) {
		payload = buildClioPayload(modelVersion, prompt, aspectRatio, resolution)
		return c.submitClio(ctx, submitSess, pollSess, token, cookie, payload)
	}
	return data, meta, err
}

func (c *Client) submitClio(ctx context.Context, submitSess, pollSess *tlsSession, token, cookie string, payload map[string]any) ([]byte, map[string]any, error) {
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, clioImagingURL, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	req = req.WithContext(ctx)
	req.Header = http.Header{
		"accept":        {"application/json"},
		"authorization": {"Bearer " + strings.TrimSpace(token)},
		"content-type":  {"application/json"},
		"referer":       {"https://firefly.adobe.com/"},
		"user-agent":    {submitSess.fp.userAgent},
		"x-api-key":     {c.apiKey},
		http.HeaderOrderKey: {
			"accept", "authorization", "content-type", "referer", "user-agent", "x-api-key",
		},
	}
	if cookie = strings.TrimSpace(cookie); cookie != "" {
		req.Header.Set("cookie", cookie)
	}
	resp, err := submitSess.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrTemporaryUpstream, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode == 408 || (resp.StatusCode != 200 && (strings.Contains(string(respBody), "system under load") || strings.Contains(string(respBody), "timeout_error"))) {
		return nil, nil, fmt.Errorf("%w: %s", ErrSession408, clip(respBody, 300))
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, nil, fmt.Errorf("%w (clio %d %s: %s)", ErrAuth, resp.StatusCode, resp.Header.Get("x-access-error"), clip(respBody, 300))
	}
	if resp.StatusCode == 429 || resp.StatusCode == 451 || resp.StatusCode >= 500 {
		return nil, nil, fmt.Errorf("%w (clio %d: %s)", ErrDeadUpstream, resp.StatusCode, clip(respBody, 300))
	}
	if resp.StatusCode != 200 {
		return nil, nil, fmt.Errorf("clio submit rejected: %d %s", resp.StatusCode, clip(respBody, 300))
	}
	var payloadResp map[string]any
	if err := json.Unmarshal(respBody, &payloadResp); err != nil {
		return nil, nil, err
	}
	links, _ := payloadResp["links"].(map[string]any)
	result, _ := links["result"].(map[string]any)
	href := strings.TrimSpace(stringValue(result["href"]))
	if href == "" {
		if s, ok := links["result"].(string); ok {
			href = strings.TrimSpace(s)
		}
	}
	if href == "" {
		return nil, nil, errors.New("clio submit ok but no poll url")
	}
	meta, data, err := c.pollImage(ctx, pollSess, token, normalizePollURL(href), true)
	return data, meta, err
}

func (c *Client) pollImage(ctx context.Context, sess *tlsSession, token, pollURL string, downloadResult bool) (map[string]any, []byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("adobe generation timed out: %w", err)
		}

		req, err := http.NewRequest(http.MethodGet, pollURL, nil)
		if err != nil {
			return nil, nil, err
		}
		req = req.WithContext(ctx)
		req.Header = http.Header{
			"authorization": {"Bearer " + strings.TrimSpace(token)},
			"x-api-key":     {c.apiKey},
			"accept":        {"*/*"},
			"origin":        {"https://firefly.adobe.com"},
			"referer":       {"https://firefly.adobe.com/"},
			"user-agent":    {sess.fp.userAgent},
			http.HeaderOrderKey: {
				"authorization",
				"accept",
				"origin",
				"referer",
				"user-agent",
				"x-api-key",
			},
		}

		resp, err := sess.client.Do(req)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %v", ErrTemporaryUpstream, err)
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, nil, readErr
		}
		if b := string(body); strings.Contains(b, "system under load") || strings.Contains(b, "timeout_error") {
			return nil, nil, ErrTemporaryUpstream
		}
		if isContentRejection(resp.StatusCode, string(body)) {
			return nil, nil, fmt.Errorf("%w: %s", ErrContentRejected, clip(body, 300))
		}
		if resp.StatusCode == 429 || resp.StatusCode == 451 || resp.StatusCode >= 500 {
			return nil, nil, fmt.Errorf("%w (poll %d: %s)", ErrDeadUpstream, resp.StatusCode, clip(body, 300))
		}
		if isClassifierGlitch(resp.StatusCode, string(body)) {
			return nil, nil, fmt.Errorf("%w (poll classifier: %s)", ErrTemporaryUpstream, clip(body, 300))
		}
		if resp.StatusCode != 200 {
			return nil, nil, fmt.Errorf("adobe poll failed: %d %s", resp.StatusCode, clip(body, 300))
		}

		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, nil, err
		}
		if outputs, ok := payload["outputs"].([]any); ok && len(outputs) > 0 {
			if first, ok := outputs[0].(map[string]any); ok {
				if image, ok := first["image"].(map[string]any); ok {
					if url := strings.TrimSpace(stringValue(image["presignedUrl"])); url != "" {
						payload["image_url"] = url
						if !downloadResult {
							return payload, nil, nil
						}
						data, err := c.download(ctx, sess, url)
						if err != nil {
							return nil, nil, err
						}
						return payload, data, nil
					}
				}
			}
		}

		status := strings.ToUpper(strings.TrimSpace(stringValue(payload["status"])))
		if status == "FAILED" || status == "CANCELLED" || status == "ERROR" {
			return nil, nil, fmt.Errorf("adobe job failed: %s", clip(body, 300))
		}
		time.Sleep(3 * time.Second)
	}
}

// download 拉 Adobe presigned S3 产物。产物已生成，网络抖动不能废掉整单，
// 退避重试后再放弃。
const downloadTimeout = 3 * time.Minute

func (c *Client) download(parent context.Context, sess *tlsSession, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), downloadTimeout)
	defer cancel()
	var data []byte
	var err error
	for _, wait := range []time.Duration{0, 1 * time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second} {
		if wait > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}
		data, err = c.downloadOnce(ctx, sess, url)
		if err == nil || !errors.Is(err, ErrTemporaryUpstream) {
			break
		}
	}
	return data, err
}

func (c *Client) downloadOnce(ctx context.Context, sess *tlsSession, url string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req = req.WithContext(ctx)
	req.Header = http.Header{
		"accept":     {"*/*"},
		"user-agent": {sess.fp.userAgent},
		http.HeaderOrderKey: {
			"accept",
			"user-agent",
		},
	}
	resp, err := sess.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTemporaryUpstream, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 500 {
			return nil, fmt.Errorf("%w: adobe download failed: %d %s", ErrTemporaryUpstream, resp.StatusCode, clip(body, 200))
		}
		return nil, fmt.Errorf("adobe download failed: %d %s", resp.StatusCode, clip(body, 200))
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%w: read body: %v", ErrTemporaryUpstream, err)
	}
	return data, nil
}

// fingerprint 把 TLS ClientProfile 和配套浏览器头绑在一起，JA3/JA4 与
// UA/client hints 在单个请求内保持一致。
type fingerprint struct {
	profile   profiles.ClientProfile
	userAgent string
	secCHUA   string
	platform  string // 带引号的 sec-ch-ua-platform 值，如 `"Windows"`
}

const (
	osWindows = iota
	osMac
)

func newFirefoxFingerprint(profile profiles.ClientProfile, rv, osKind int) fingerprint {
	ua := fmt.Sprintf("Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:%d.0) Gecko/20100101 Firefox/%d.0", rv, rv)
	if osKind == osMac {
		ua = fmt.Sprintf("Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:%d.0) Gecko/20100101 Firefox/%d.0", rv, rv)
	}
	return fingerprint{profile: profile, userAgent: ua}
}

// adobeFingerprints:提交指纹必须与 sherlock realm 铸造 ARP 时声明的一致
// （Firefox 152 / Windows，见 pool.sherlockUA）。之前提交随机挑 FF148 的
// Windows/Mac，和铸 ARP 的 UA 对不上——服务端按"会话指纹不一致"直接 408。
var adobeFingerprints = []fingerprint{
	newFirefoxFingerprint(profiles.Firefox_148, 152, osWindows),
}

// edgeFingerprint:账号 cookie / ARP 都来自真实 Edge/Chromium 时，提交也必须
// 说同一套 UA + client hints。ARP 会话是铸它的浏览器指纹绑定的——用 Firefox
// 的 UA 去提交 Edge 铸的 ARP，服务端直接判会话不一致回 408。
func edgeFingerprint() fingerprint {
	return fingerprint{
		profile:   profiles.Chrome_133,
		userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36 Edg/155.0.0.0",
		secCHUA:   `"Microsoft Edge";v="155", "Chromium";v="155", "Not(A:Brand";v="24"`,
		platform:  `"Windows"`,
	}
}

// chrome144Fingerprint:线上实测能出图的组合是 Chrome 144（UA + sec-ch-ua +
// Chrome TLS）。账号 cookie / ARP 来自 Chrome 时必须说同一套。
func chrome144Fingerprint() fingerprint {
	return fingerprint{
		profile:   profiles.Chrome_144,
		userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Safari/537.36",
		secCHUA:   `"Not(A:Brand";v="8", "Chromium";v="144", "Google Chrome";v="144"`,
		platform:  `"Windows"`,
	}
}

// chrome150Fingerprint: tls-client 的默认/最新 Chrome 档，JA3/JA4 更贴近当前
// 线上 Chrome；用于排查“TLS 指纹被识别”导致的 408。
func chrome150Fingerprint() fingerprint {
	return fingerprint{
		profile:   profiles.Chrome_150,
		userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36",
		secCHUA:   `"Not(A:Brand";v="24", "Chromium";v="150", "Google Chrome";v="150"`,
		platform:  `"Windows"`,
	}
}

func acceptLang() string {
	if v := strings.TrimSpace(os.Getenv("ADOBE_ACCEPT_LANG")); v != "" {
		return v
	}
	return "zh-CN,zh;q=0.9,en;q=0.8,en-GB;q=0.7,en-US;q=0.6"
}

func randomFingerprint() fingerprint {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ADOBE_FP"))) {
	case "edge":
		return edgeFingerprint()
	case "chrome":
		return chrome144Fingerprint()
	case "chrome150":
		return chrome150Fingerprint()
	}
	return adobeFingerprints[rand.Intn(len(adobeFingerprints))]
}

// tlsSession TLS client + 配套指纹，保证下游头构造广告同一 UA/CH。
type tlsSession struct {
	client tlsclient.HttpClient
	fp     fingerprint
}

// newTLSClient 走配置代理；newDirectTLSClient 永远走本机。只有生图提交走
// 代理；参考图上传、轮询、产物下载走本机。
func (c *Client) newTLSClient() (*tlsSession, error) {
	return c.newTLSSession(randomFingerprint(), true)
}

func (c *Client) newDirectTLSClient() (*tlsSession, error) {
	return c.newTLSSession(randomFingerprint(), false)
}

func (c *Client) newTLSSession(fp fingerprint, useProxy bool) (*tlsSession, error) {
	options := []tlsclient.HttpClientOption{
		tlsclient.WithTimeoutSeconds(60),
		tlsclient.WithClientProfile(fp.profile),
		tlsclient.WithNotFollowRedirects(),
		tlsclient.WithRandomTLSExtensionOrder(),
	}
	if useProxy && c.proxy != "" {
		options = append(options, tlsclient.WithProxyUrl(c.proxy))
	}
	client, err := tlsclient.NewHttpClient(tlsclient.NewNoopLogger(), options...)
	if err != nil {
		return nil, err
	}
	return &tlsSession{client: client, fp: fp}, nil
}

func exchangeCookieWithTLSClient(ctx context.Context, sess *tlsSession, cookie string) (*CookieExchangeResult, error) {
	cookie = normalizeCookie(cookie)
	if cookie == "" {
		return nil, ErrAdobeCookieEmpty
	}

	body := "client_id=" + clientID + "&guest_allowed=true&scope=" + strings.ReplaceAll(scopeValue, ",", "%2C")
	payload, err := doCookieExchange(ctx, sess, cookie, body, "https://new.express.adobe.com")
	if err != nil {
		return nil, err
	}
	token := strings.TrimSpace(stringValue(payload["access_token"]))
	if token == "" {
		if b, e := json.Marshal(payload); e == nil {
			return nil, fmt.Errorf("adobe cookie exchange missing access_token: %s", clip(b, 300))
		}
		return nil, errors.New("adobe cookie exchange missing access_token")
	}
	// 关键：把 cookie 里自带的 sherlockToken（注册/登录时浏览器铸出的真
	// ARP，带真实 Arkose payload）按 token 缓存下来。3p 端点只认这种真 ARP；
	// 合成的一律 408。之前 CacheARP 只定义没调用，等于每次都走合成。
	if arp := ARPFromCookie(cookie); arp != "" {
		CacheARP(token, arp)
	}
	// Express token(projectx_webapp)覆盖图像模型；再按 user_id 铸一枚
	// clio-playground-web token（带 creative_production scope，Firefly 原生
	// 模型需要）。cookie 缺 ims_sid 只能铸匿名 guest token——直接换不成，
	// 避免把死号放进池。
	uid := ExtractAccountID(token)
	if uid == "" {
		return nil, errors.New("adobe cookie has no IMS session (ims_sid); minted token is anonymous")
	}
	clioBody := "client_id=" + clioClientID + "&scope=" + strings.ReplaceAll(clioScopeValue, ",", "%2C") + "&user_id=" + url.QueryEscape(uid)
	if clioPayload, err := doCookieExchange(ctx, sess, cookie, clioBody, "https://firefly.adobe.com"); err == nil {
		if clioToken := strings.TrimSpace(stringValue(clioPayload["access_token"])); clioToken != "" {
			return &CookieExchangeResult{
				AccessToken:  clioToken,
				ExpiresIn:    intValue(clioPayload["expires_in"]),
				Raw:          clioPayload,
				ExpressToken: token,
			}, nil
		}
	}
	return &CookieExchangeResult{
		AccessToken:  token,
		ExpiresIn:    intValue(payload["expires_in"]),
		Raw:          payload,
		ExpressToken: token,
	}, nil
}

func doCookieExchange(ctx context.Context, sess *tlsSession, cookie, body, origin string) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodPost, refreshURL, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req = req.WithContext(ctx)
	req.Header = http.Header{
		"accept":          {"*/*"},
		"accept-language": {"en-US,en;q=0.9"},
		"content-type":    {"application/x-www-form-urlencoded;charset=UTF-8"},
		"cookie":          {cookie},
		"origin":          {origin},
		"referer":         {origin + "/"},
		"user-agent":      {sess.fp.userAgent},
		http.HeaderOrderKey: {
			"accept", "accept-language", "content-type", "cookie",
			"origin", "referer", "user-agent",
		},
	}
	resp, err := sess.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("adobe cookie exchange network error: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("adobe cookie exchange upstream %d: %s", resp.StatusCode, clip(respBody, 200))
	}
	var payload map[string]any
	if err := json.Unmarshal(respBody, &payload); err != nil {
		return nil, fmt.Errorf("adobe cookie exchange invalid json: %w", err)
	}
	return payload, nil
}

func buildSubmitNonce(token, prompt string) string {
	claims := decodeJWTPayload(token)
	userID := strings.TrimSpace(stringValue(claims["user_id"]))
	if userID == "" {
		userID = strings.TrimSpace(stringValue(claims["aa_id"]))
	}
	if userID == "" {
		userID = strings.TrimSpace(stringValue(claims["sub"]))
	}
	prompt = strings.TrimSpace(prompt)
	if userID == "" || prompt == "" {
		return ""
	}
	if len(prompt) > 256 {
		prompt = prompt[:256]
	}
	sum := sha256.Sum256([]byte(userID + "-" + prompt))
	return hex.EncodeToString(sum[:])
}

func ExtractAccountID(token string) string {
	claims := decodeJWTPayload(token)
	userID := strings.TrimSpace(stringValue(claims["user_id"]))
	if userID == "" {
		userID = strings.TrimSpace(stringValue(claims["aa_id"]))
	}
	if userID == "" {
		userID = strings.TrimSpace(stringValue(claims["sub"]))
	}
	return userID
}

func normalizePollURL(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	host := parsed.Hostname()
	if !strings.HasPrefix(host, "firefly-epo") {
		return raw
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) == 0 {
		return raw
	}
	jobID := strings.TrimSpace(parts[len(parts)-1])
	hostSuffix := strings.TrimPrefix(host, "firefly-epo")
	hostSuffix = strings.SplitN(hostSuffix, ".", 2)[0]
	if len(hostSuffix) != 4 {
		return raw
	}
	for _, ch := range hostSuffix {
		if ch < '0' || ch > '9' {
			return raw
		}
	}
	return "https://bks-epo" + hostSuffix + ".adobe.io/v2/jobs/result/" + jobID + "?host=" + parsed.Host + "/"
}

func clip(v []byte, n int) string {
	s := strings.TrimSpace(string(v))
	if len(s) <= n {
		return s
	}
	return s[:n]
}
