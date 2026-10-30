package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/provider/chatgpt"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// openAILogin 是「账号----密码----2FA----accesstoken」导入后落库的凭据信封。
// 既保存可直接使用的 accessToken，也保存可重新登录所需的账号密码与 TOTP。
type openAILogin struct {
	Kind        string `json:"kind"` // 固定 "openai-login"
	Email       string `json:"email,omitempty"`
	Password    string `json:"password,omitempty"`
	TOTP        string `json:"totp,omitempty"`
	AccessToken string `json:"accessToken"`
	ExpiresAt   int64  `json:"expiresAt"` // Unix 秒
}

const openAILoginKind = "openai-login"

func parseOpenAILogin(cred string) (*openAILogin, bool) {
	c := strings.TrimSpace(cred)
	if !strings.HasPrefix(c, "{") {
		return nil, false
	}
	var l openAILogin
	if err := json.Unmarshal([]byte(c), &l); err != nil || l.Kind != openAILoginKind {
		return nil, false
	}
	return &l, true
}

func encodeOpenAILogin(l *openAILogin) string {
	l.Kind = openAILoginKind
	b, _ := json.Marshal(l)
	return string(b)
}

// OpenAIAccessToken 把落库凭据还原成 chatgpt 客户端要的 accessToken。
// 兼容历史纯 JWT 凭据。
func OpenAIAccessToken(cred string) string {
	if l, ok := parseOpenAILogin(cred); ok && l.AccessToken != "" {
		return l.AccessToken
	}
	return cred
}

// OpenAICredentialExpiry 返回凭据信封的到期时间（非信封返回零值）。
func OpenAICredentialExpiry(cred string) time.Time {
	if l, ok := parseOpenAILogin(cred); ok && l.ExpiresAt > 0 {
		return time.Unix(l.ExpiresAt, 0)
	}
	return time.Time{}
}

// parseOpenAIFormat 解析「账号----密码----2FA----accesstoken」。
// 2FA / accesstoken 允许为空。
// 从右往左识别 token / 2FA，这样密码里带 "----" 也能正确解析。
func parseOpenAIFormat(line string) (email, pass, totp, token string, ok bool) {
	parts := strings.Split(strings.TrimSpace(line), "----")
	if len(parts) < 4 {
		return "", "", "", "", false
	}
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		clean = append(clean, strings.TrimSpace(p))
	}
	token = clean[len(clean)-1]
	totp = clean[len(clean)-2]
	email = clean[0]
	pass = strings.Join(clean[1:len(clean)-2], "----")
	if !strings.Contains(email, "@") || pass == "" {
		return "", "", "", "", false
	}
	// token 必须是 JWT 或空
	if token != "" && strings.Count(token, ".") != 2 {
		return "", "", "", "", false
	}
	return email, pass, totp, token, true
}

// buildOpenAICredential 校验现有 token；过期则用浏览器重新登录。
func buildOpenAICredential(ctx context.Context, proxy, email, pass, totp, token string) (string, int64, error) {
	now := time.Now()
	if token != "" {
		exp := chatgpt.JWTLifetime(token)
		if exp.IsZero() || exp.Sub(now) > 30*time.Minute {
			// token 仍可用（或无法判定到期），直接落库
			expUnix := int64(0)
			if !exp.IsZero() {
				expUnix = exp.Unix()
			}
			return encodeOpenAILogin(&openAILogin{
				Email: email, Password: pass, TOTP: totp,
				AccessToken: token, ExpiresAt: expUnix,
			}), expUnix, nil
		}
	}
	// 过期/缺失 → 纯 HTTP 登录（tls-client 指纹，不需要浏览器）
	res, err := chatgpt.Login(ctx, email, pass, totp, proxy)
	if err != nil {
		return "", 0, err
	}
	newToken, exp := res.AccessToken, res.ExpiresAt
	expUnix := int64(0)
	if !exp.IsZero() {
		expUnix = exp.Unix()
	}
	return encodeOpenAILogin(&openAILogin{
		Email: email, Password: pass, TOTP: totp,
		AccessToken: newToken, ExpiresAt: expUnix,
	}), expUnix, nil
}

// RunOpenAITokenRefresh 每 10 分钟检查一次：到期时间在 30 分钟内的 OpenAI 登录型
// 账号自动重新登录换 token。失败只记状态，不把号判死。
func RunOpenAITokenRefresh(ctx context.Context, db *platform.DB, secret string) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		accounts, err := db.Q.ListProviderAccounts(ctx)
		if err != nil {
			continue
		}
		now := time.Now()
		for _, a := range accounts {
			if a.Provider != "openai" {
				continue
			}
			plain, derr := DecryptKey(secret, a.Credential)
			if derr != nil {
				continue
			}
			l, ok := parseOpenAILogin(plain)
			if !ok || l.Email == "" || l.Password == "" {
				continue
			}
			// failed 的号（多为 401 提前吊销）不看过期时间，直接重登救活；
			// 正常号只在到期前 30 分钟内才刷。
			if a.Status != "failed" && l.ExpiresAt > 0 && time.Unix(l.ExpiresAt, 0).Sub(now) > 30*time.Minute {
				continue
			}
			_ = reloginOpenAIAccount(ctx, db.Q, secret, a)
		}
	}
}

// reloginOpenAIAccount 对单个账号执行完整重登换 token。
// 成功：新凭据落库并复活 normal；失败：保持原状态只记 note（下次还能试）。
func reloginOpenAIAccount(ctx context.Context, q *store.Queries, secret string, a store.ProviderAccount) error {
	plain, err := DecryptKey(secret, a.Credential)
	if err != nil {
		return err
	}
	l, ok := parseOpenAILogin(plain)
	if !ok || l.Email == "" || l.Password == "" {
		return errors.New("凭据不是登录型，无法重登")
	}
	proxy, _ := ResolveUpstreamProxy(ctx, q)
	rctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	newCred, exp, lerr := buildOpenAICredential(rctx, proxy, l.Email, l.Password, l.TOTP, "")
	cancel()
	if lerr != nil {
		_ = q.SetAccountStatus(ctx, store.SetAccountStatusParams{
			Status: a.Status, Note: "token 刷新失败: " + truncateStr(lerr.Error(), 120), ID: a.ID,
		})
		return lerr
	}
	cipher, cerr := EncryptKey(secret, newCred)
	if cerr != nil {
		return cerr
	}
	_ = q.SetAccountTokenExpiry(ctx, a.ID, exp, cipher)
	_ = q.SetAccountStatus(ctx, store.SetAccountStatusParams{
		Status: "normal", Note: "", ID: a.ID,
	})
	return nil
}

// ReloginAccount 供 401 当场触发：异步完整重登，成功则复活回池。
// 重登走的是登录流程（数秒到几十秒），调用方应放 goroutine 里跑。
func ReloginAccount(ctx context.Context, q *store.Queries, secret string, a store.ProviderAccount) error {
	return reloginOpenAIAccount(ctx, q, secret, a)
}

func truncateStr(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}
