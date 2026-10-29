package authflow

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

func jsonMap(body []byte) (map[string]any, error) {
	var out map[string]any
	if len(strings.TrimSpace(string(body))) == 0 {
		return map[string]any{}, nil
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func str(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	switch v := m[key].(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
		return fmt.Sprintf("%v", v)
	}
}

func dict(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if d, ok := m[key].(map[string]any); ok {
		return d
	}
	return nil
}

// pageType / payload / continue_url：auth step JSON 的标准取法（上游同口径）。
func pageTypeOf(data map[string]any) string {
	page := dict(data, "page")
	if page == nil {
		return ""
	}
	return strings.TrimSpace(str(page, "type"))
}

func pagePayloadOf(data map[string]any) map[string]any {
	page := dict(data, "page")
	if page == nil {
		return nil
	}
	return dict(page, "payload")
}

// continueURLOf 顶层 continue_url，其次 page.type=external_url 时的 payload.url。
func continueURLOf(data map[string]any) string {
	if cu := strings.TrimSpace(str(data, "continue_url")); cu != "" {
		return cu
	}
	if pageTypeOf(data) == "external_url" {
		if u := strings.TrimSpace(str(pagePayloadOf(data), "url")); u != "" {
			return u
		}
	}
	return ""
}

// normalizeContinueURL 相对路径补全 + workspace 页在 flow 里再处理。
func normalizeContinueURL(cu string) string {
	cu = strings.TrimSpace(cu)
	if cu == "" {
		return ""
	}
	if strings.HasPrefix(cu, "/") {
		u, err := url.Parse("https://auth.openai.com" + cu)
		if err == nil {
			return u.String()
		}
		return "https://auth.openai.com" + cu
	}
	return cu
}

// queryFirst 从 URL 里按 key 顺序取第一个非空 query 参数。
func queryFirst(rawURL string, keys ...string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	q := u.Query()
	for _, k := range keys {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			return v
		}
	}
	return ""
}

func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func urlEncodeForm(pairs map[string]string) string {
	values := url.Values{}
	for k, v := range pairs {
		values.Set(k, v)
	}
	return values.Encode()
}

func parseURL(raw string) (*url.URL, error) { return url.Parse(raw) }

var b32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// totpCode 按 RFC6238（SHA1/30s/6位）从 base32 secret 算验证码。
// t 可偏移到相邻时间窗，用于 activate 失败时的重试。
func totpCode(secret string, t time.Time) (string, error) {
	key, err := b32NoPad.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		return "", err
	}
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(t.Unix()/30))
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)
	off := int(sum[len(sum)-1] & 0x0f)
	code := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", code%1000000), nil
}

// addQueryParam 往 URL 追加 query 参数（已存在同 key 则不动）。
func addQueryParam(rawURL, key, val string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	if q.Get(key) == "" {
		q.Set(key, val)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// delQueryParam 移除 URL 上的 query 参数。
func delQueryParam(rawURL, key string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	q.Del(key)
	u.RawQuery = q.Encode()
	return u.String()
}

// b64urlDecodeJWT 解 JWT 中间段（cookie 里 workspace 提取用）。
func b64urlDecodeJWT(payload string) (map[string]any, error) {
	payload = strings.TrimSpace(payload)
	if pad := len(payload) % 4; pad != 0 {
		payload += strings.Repeat("=", 4-pad)
	}
	raw, err := decodeBase64URL(payload)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
