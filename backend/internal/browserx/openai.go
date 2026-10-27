package browserx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

// openAISession 是 /api/auth/session 里我们关心的字段。
type openAISession struct {
	AccessToken string `json:"accessToken"`
	Expires     string `json:"expires"`
	User        struct {
		Email string `json:"email"`
	} `json:"user"`
}

// JWTLifetime 解出 JWT 的 exp（无 exp 返回零值）。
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

// LoginOpenAI 用无头浏览器登录 chatgpt.com，返回 accessToken 及其到期时间。
// 支持账号密码 + （可选）TOTP；不支持短信/邮箱验证码。
func LoginOpenAI(ctx context.Context, email, password, secret string) (string, time.Time, error) {
	if err := Ensure(ctx); err != nil {
		return "", time.Time{}, err
	}
	m := Default
	m.mu.Lock()
	bin, proxy := m.bin, m.proxy
	m.mu.Unlock()

	l := launcher.New().Bin(bin).HeadlessNew(true).NoSandbox(true).Leakless(false)
	if proxy != "" {
		l = l.Set("proxy-server", proxy)
	}
	url, err := l.Launch()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("browser: 启动失败: %w", err)
	}
	defer l.Cleanup()

	browser := rod.New().ControlURL(url)
	if err := browser.Connect(); err != nil {
		return "", time.Time{}, fmt.Errorf("browser: 连接失败: %w", err)
	}
	defer browser.MustClose()

	page, err := browser.Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil {
		return "", time.Time{}, err
	}
	page = page.Context(ctx).Timeout(4 * time.Minute)

	if err := page.Navigate("https://chatgpt.com/auth/login"); err != nil {
		return "", time.Time{}, err
	}
	page.MustWaitLoad()
	time.Sleep(4 * time.Second)

	// 邮箱
	if !inputFirst(page, []string{`input[type="email"]`, `input[name="email"]`, `#email-input`}, email) {
		// 有些版本先给「Continue with email」按钮
		clickByText(page, "Continue with email")
		time.Sleep(2 * time.Second)
		inputFirst(page, []string{`input[type="email"]`, `input[name="email"]`}, email)
	}
	clickByText(page, "Continue")
	time.Sleep(4 * time.Second)

	// 密码
	if !inputFirst(page, []string{`input[type="password"]`, `input[name="password"]`}, password) {
		return "", time.Time{}, errors.New("browser: 未找到密码输入框（登录页结构可能变了）")
	}
	clickByText(page, "Continue")
	time.Sleep(6 * time.Second)

	// 可选的 TOTP
	if strings.Contains(page.MustInfo().URL, "totp") || strings.Contains(page.MustInfo().URL, "mfa") {
		if secret == "" {
			return "", time.Time{}, errors.New("browser: 该账号需要 2FA，导入格式应为 账号----密码----2FA----accesstoken")
		}
		code, cerr := TOTP(secret, time.Now())
		if cerr != nil {
			return "", time.Time{}, cerr
		}
		if !inputFirst(page, []string{`input[type="tel"]`, `input[type="text"]`, `input[name="code"]`}, code) {
			return "", time.Time{}, errors.New("browser: 未找到 2FA 输入框")
		}
		clickByText(page, "Continue")
		time.Sleep(6 * time.Second)
	}

	// 回到 chatgpt 并取 session
	_ = page.Navigate("https://chatgpt.com/")
	page.MustWaitLoad()
	time.Sleep(5 * time.Second)

	res, err := page.Eval(`async () => {
        const r = await fetch('/api/auth/session', { credentials: 'include' });
        return await r.text();
    }`)
	if err != nil {
		return "", time.Time{}, err
	}
	body := res.Value.Str()
	var sess openAISession
	if err := json.Unmarshal([]byte(body), &sess); err != nil {
		return "", time.Time{}, fmt.Errorf("browser: session 解析失败: %w", err)
	}
	if sess.AccessToken == "" {
		return "", time.Time{}, errors.New("browser: 未拿到 accessToken（可能被要求验证码/短信验证）")
	}
	exp := JWTLifetime(sess.AccessToken)
	if exp.IsZero() {
		if t, perr := time.Parse(time.RFC3339, sess.Expires); perr == nil {
			exp = t
		}
	}
	return sess.AccessToken, exp, nil
}

func inputFirst(page *rod.Page, selectors []string, value string) bool {
	for _, sel := range selectors {
		el, err := page.Element(sel)
		if err != nil || el == nil {
			continue
		}
		if vis, _ := el.Visible(); !vis {
			continue
		}
		_ = el.Input(value)
		return true
	}
	return false
}
