package chatgpt

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
)

// 纯 HTTP 登录 chatgpt.com（等价于网页流程，不需要浏览器）：
//
//	GET  /api/auth/csrf
//	POST /api/auth/signin/openai      → auth.openai.com/oauth/authorize
//	GET  authorize（跟随跳转）         → /log-in/password
//	POST auth.openai.com/api/accounts/password/verify
//	POST /api/accounts/mfa/issue_challenge + /mfa/verify（TOTP）
//	GET  continue_url（callback）→ 写会话 cookie
//	GET  /api/auth/session            → accessToken
type LoginResult struct {
	AccessToken string
	ExpiresAt   time.Time
	Email       string
}

type loginClient struct {
	h     tls_client.HttpClient
	proxy string
}

const (
	chatgptOrigin = "https://chatgpt.com"
	authOrigin    = "https://auth.openai.com"
	uaLogin       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Safari/537.36"
)

func newLoginClient(proxy string) (*loginClient, error) {
	opts := []tls_client.HttpClientOption{
		tls_client.WithTimeoutSeconds(90),
		tls_client.WithClientProfile(profiles.Chrome_144),
		tls_client.WithCookieJar(tls_client.NewCookieJar()),
	}
	if proxy != "" {
		opts = append(opts, tls_client.WithProxyUrl(proxy))
	}
	h, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), opts...)
	if err != nil {
		return nil, err
	}
	return &loginClient{h: h, proxy: proxy}, nil
}

func (c *loginClient) do(ctx context.Context, method, url string, body []byte, contentType, referer string) (*fhttp.Response, []byte, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := fhttp.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", uaLogin)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	req.Header.Set("Origin", strings.TrimSuffix(url, "/"))
	resp, err := c.h.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return resp, raw, nil
}

// Login 用账号密码（可选 TOTP）换取 chatgpt.com accessToken。
func Login(ctx context.Context, email, password, totpSecret, proxy string) (*LoginResult, error) {
	c, err := newLoginClient(proxy)
	if err != nil {
		return nil, err
	}
	loggingID := uuidLike()

	// 1) CSRF
	_, raw, err := c.do(ctx, fhttp.MethodGet, chatgptOrigin+"/api/auth/csrf", nil, "", chatgptOrigin+"/")
	if err != nil {
		return nil, fmt.Errorf("csrf: %w", err)
	}
	var csrf struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(raw, &csrf); err != nil || csrf.CSRFToken == "" {
		return nil, errors.New("chatgpt: csrf 获取失败（可能被风控/需要代理）")
	}

	// 2) 发起登录，拿到 auth.openai.com 授权地址
	q := fmt.Sprintf("?prompt=login&screen_hint=login_or_signup&auth_session_logging_id=%s&login_hint=%s",
		loggingID, urlQueryEscape(email))
	form := fmt.Sprintf("csrfToken=%s&callbackUrl=%s&json=true",
		urlQueryEscape(csrf.CSRFToken), urlQueryEscape(chatgptOrigin+"/"))
	resp, raw, err := c.do(ctx, fhttp.MethodPost, chatgptOrigin+"/api/auth/signin/openai"+q,
		[]byte(form), "application/x-www-form-urlencoded", chatgptOrigin+"/auth/login")
	if err != nil {
		return nil, fmt.Errorf("signin: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("chatgpt: signin HTTP %d", resp.StatusCode)
	}
	var signin struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &signin); err != nil || signin.URL == "" {
		return nil, errors.New("chatgpt: signin 未返回授权地址")
	}

	// 3) 跟随授权跳转（tls-client 默认跟随重定向），建立 auth.openai.com 会话
	if _, _, err := c.do(ctx, fhttp.MethodGet, signin.URL, nil, "", chatgptOrigin+"/"); err != nil {
		return nil, fmt.Errorf("authorize: %w", err)
	}

	// 4) 提交密码
	pwBody, _ := json.Marshal(map[string]string{"password": password})
	resp, raw, err = c.do(ctx, fhttp.MethodPost, authOrigin+"/api/accounts/password/verify",
		pwBody, "application/json", authOrigin+"/log-in/password")
	if err != nil {
		return nil, fmt.Errorf("password: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("chatgpt: 密码校验失败 HTTP %d: %s", resp.StatusCode, snippet(raw))
	}
	var pwResp struct {
		ContinueURL string `json:"continue_url"`
		Page        struct {
			Type    string `json:"type"`
			Payload struct {
				FactorID string `json:"factor_id"`
				Factors  []struct {
					ID         string `json:"id"`
					FactorType string `json:"factor_type"`
				} `json:"factors"`
			} `json:"payload"`
		} `json:"page"`
	}
	_ = json.Unmarshal(raw, &pwResp)

	factorID := pwResp.Page.Payload.FactorID
	for _, f := range pwResp.Page.Payload.Factors {
		if strings.EqualFold(f.FactorType, "totp") {
			factorID = f.ID
			break
		}
	}
	continueURL := pwResp.ContinueURL

	// 5) TOTP（如需要）
	if factorID != "" {
		if totpSecret == "" {
			return nil, errors.New("chatgpt: 该账号需要 2FA，导入格式应为 账号----密码----2FA----accesstoken")
		}
		issue, _ := json.Marshal(map[string]any{"id": factorID, "type": "totp", "force_fresh_challenge": false})
		if _, _, err := c.do(ctx, fhttp.MethodPost, authOrigin+"/api/accounts/mfa/issue_challenge",
			issue, "application/json", authOrigin+"/mfa-challenge/"+factorID); err != nil {
			return nil, fmt.Errorf("mfa challenge: %w", err)
		}
		code, cerr := TOTP(totpSecret, time.Now())
		if cerr != nil {
			return nil, cerr
		}
		ver, _ := json.Marshal(map[string]any{"id": factorID, "type": "totp", "code": code})
		resp, raw, err = c.do(ctx, fhttp.MethodPost, authOrigin+"/api/accounts/mfa/verify",
			ver, "application/json", authOrigin+"/mfa-challenge/"+factorID)
		if err != nil {
			return nil, fmt.Errorf("mfa verify: %w", err)
		}
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("chatgpt: TOTP 校验失败 HTTP %d: %s", resp.StatusCode, snippet(raw))
		}
		var mv struct {
			ContinueURL string `json:"continue_url"`
		}
		_ = json.Unmarshal(raw, &mv)
		if mv.ContinueURL != "" {
			continueURL = mv.ContinueURL
		}
	}

	if continueURL == "" {
		return nil, errors.New("chatgpt: 登录未返回 continue_url（可能需要额外验证）")
	}

	// 6) 回调种会话 cookie
	if _, _, err := c.do(ctx, fhttp.MethodGet, continueURL, nil, "", authOrigin+"/"); err != nil {
		return nil, fmt.Errorf("callback: %w", err)
	}

	// 7) 取 session
	_, raw, err = c.do(ctx, fhttp.MethodGet, chatgptOrigin+"/api/auth/session", nil, "", chatgptOrigin+"/")
	if err != nil {
		return nil, fmt.Errorf("session: %w", err)
	}
	var sess struct {
		AccessToken string `json:"accessToken"`
		Expires     string `json:"expires"`
		User        struct {
			Email string `json:"email"`
		} `json:"user"`
	}
	if err := json.Unmarshal(raw, &sess); err != nil {
		return nil, fmt.Errorf("chatgpt: session 解析失败: %w", err)
	}
	if sess.AccessToken == "" {
		return nil, errors.New("chatgpt: 未拿到 accessToken（可能需要手机/邮箱验证）")
	}
	exp := JWTLifetime(sess.AccessToken)
	if exp.IsZero() {
		if t, perr := time.Parse(time.RFC3339, sess.Expires); perr == nil {
			exp = t
		}
	}
	mail := sess.User.Email
	if mail == "" {
		mail = email
	}
	return &LoginResult{AccessToken: sess.AccessToken, ExpiresAt: exp, Email: mail}, nil
}

// JWTLifetime 解出 JWT 的 exp。
func JWTLifetime(token string) time.Time {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return time.Time{}
	}
	seg := parts[1]
	if pad := len(seg) % 4; pad != 0 {
		seg += strings.Repeat("=", 4-pad)
	}
	raw, err := base64.URLEncoding.DecodeString(seg)
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil || claims.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0)
}

// TOTP 生成 6 位验证码。
func TOTP(secret string, now time.Time) (string, error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	if pad := len(s) % 8; pad != 0 {
		s += strings.Repeat("=", 8-pad)
	}
	key, err := base32.StdEncoding.DecodeString(s)
	if err != nil {
		return "", fmt.Errorf("chatgpt: TOTP 密钥无效: %w", err)
	}
	counter := uint64(now.Unix() / 30)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[off]&0x7f)<<24 | uint32(sum[off+1])<<16 | uint32(sum[off+2])<<8 | uint32(sum[off+3])) % 1000000
	return fmt.Sprintf("%06d", code), nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

func urlQueryEscape(s string) string {
	r := strings.NewReplacer(
		"%", "%25", " ", "%20", "+", "%2B", "&", "%26", "=", "%3D",
		"?", "%3F", "/", "%2F", ":", "%3A", "@", "%40",
	)
	return r.Replace(s)
}

func uuidLike() string {
	const hex = "0123456789abcdef"
	b := make([]byte, 36)
	for i := range b {
		b[i] = hex[rand.Intn(16)]
	}
	b[8], b[13], b[18], b[23] = '-', '-', '-', '-'
	return string(b)
}
