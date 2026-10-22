package adobe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

// Adobe susi 登录协议(邮箱+密码+MFA)—— 从 adobe-pro/lib/proto.mjs 移植。
// 状态推进靠两个响应头接力:
//   x-identity-verification-token      (ivt)
//   x-ims-authentication-state-encrypted (authState)
// 每次响应都带上新值,下一跳回传最新值。

const (
	susiAuthBase   = "https://auth.services.adobe.com"
	susiAdobeID    = "https://adobeid-na1.services.adobe.com"
	susiIMS        = "https://ims-na1.adobelogin.com"
	susiClientID   = "clio-playground-web"
	susiRedirect   = "https://auth-light.identity.adobe.com/wrapper-popup-helper/index.html"
	susiUA         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Safari/537.36"
	susiScopeValue = "AdobeID,firefly_api,openid,pps.read,pps.write,additional_info.projectedProductContext,additional_info.ownerOrg,uds_read,uds_write,ab.manage,read_organizations,additional_info.roles,account_cluster.read,creative_production,tk_platform,tk_platform_sync,af_byof,profile,dii_lr_ml_unlimited"
)

// SusiMailCode 取邮箱验证码:sentAt 之后到达、发件人含 adobe 的邮件里的 6 位码。
type SusiMailCode func(ctx context.Context, sentAt time.Time) (string, error)

// SusiOptions 邮箱密码登录参数。MailCode 提供 MFA 渠道(Outlook 等),
// 缺省 nil 时遇 challenge_required 直接报错。
type SusiOptions struct {
	Email    string
	Password string
	Proxy    string
	Locale   string // 默认 ja_JP
	Country  string // 默认 JP
	MailCode SusiMailCode
	Log      func(string)
}

type susiSession struct {
	hc     *http.Client
	opts   SusiOptions
	ivt    string
	state  string
	jwt    string // susi JWT(passwordToken 返回)
	imsJwt string // imsTokens 返回
	relay  string
}

func (s *susiSession) vlog(format string, args ...any) {
	if s.opts.Log != nil {
		s.opts.Log(fmt.Sprintf(format, args...))
	}
}

func (s *susiSession) hdrs() http.Header {
	h := http.Header{
		"x-ims-clientid":  {susiClientID},
		"x-debug-id":      {s.relay},
		"accept-language": {strings.ReplaceAll(s.opts.Locale, "_", "-")},
		"origin":          {susiAuthBase},
		"referer":         {susiAuthBase + "/" + s.opts.Locale + "/deeplink.html"},
		"user-agent":      {susiUA},
		"accept":          {"application/json, text/plain, */*"},
	}
	return h
}

func (s *susiSession) authHdrs(h http.Header) http.Header {
	if s.ivt != "" {
		h.Set("x-identity-verification-token", s.ivt)
	}
	if s.state != "" {
		h.Set("x-ims-authentication-state-encrypted", s.state)
	}
	return h
}

// roll 从响应头接力最新 ivt/authState。
func (s *susiSession) roll(resp *http.Response) {
	if v := resp.Header.Get("x-identity-verification-token"); v != "" {
		s.ivt = v
	}
	if v := resp.Header.Get("x-ims-authentication-state-encrypted"); v != "" {
		s.state = v
	}
}

type susiResp struct {
	status int
	body   []byte
	json   map[string]any
}

func (s *susiSession) post(ctx context.Context, u string, hdrs http.Header, body io.Reader, ctype string) (*susiResp, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, body)
	if err != nil {
		return nil, err
	}
	for k := range hdrs {
		req.Header[k] = hdrs[k]
	}
	if ctype != "" {
		req.Header.Set("content-type", ctype)
	}
	return s.do(req)
}

func (s *susiSession) postJSON(ctx context.Context, u string, hdrs http.Header, body any) (*susiResp, error) {
	raw, _ := json.Marshal(body)
	return s.post(ctx, u, hdrs, strings.NewReader(string(raw)), "application/json")
}

func (s *susiSession) do(req *http.Request) (*susiResp, error) {
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	s.roll(resp)
	out := &susiResp{status: resp.StatusCode, body: raw}
	if ct := resp.Header.Get("content-type"); strings.Contains(ct, "json") || json.Valid(raw) {
		var j map[string]any
		if json.Unmarshal(raw, &j) == nil {
			out.json = j
		}
	}
	return out, nil
}

func (s *susiSession) get(ctx context.Context, u string, hdrs http.Header) (*susiResp, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	for k := range hdrs {
		req.Header[k] = hdrs[k]
	}
	return s.do(req)
}

// SusiSignin 邮箱+密码登录 Adobe,返回完整 cookie 头串(含 ims_sid)。
func SusiSignin(ctx context.Context, opts SusiOptions) (string, error) {
	if strings.TrimSpace(opts.Email) == "" || strings.TrimSpace(opts.Password) == "" {
		return "", errors.New("adobe susi: email/password 不能为空")
	}
	if opts.Locale == "" {
		opts.Locale = "ja_JP"
	}
	if opts.Country == "" {
		opts.Country = "JP"
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return "", err
	}
	tr := &http.Transport{}
	if opts.Proxy != "" {
		u, perr := url.Parse(opts.Proxy)
		if perr != nil {
			return "", fmt.Errorf("adobe susi proxy: %w", perr)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	s := &susiSession{
		hc:    &http.Client{Transport: tr, Jar: jar, Timeout: 60 * time.Second},
		opts:  opts,
		relay: newUUID(),
	}

	// 1) checkAccount
	r, err := s.postJSON(ctx, susiAuthBase+"/signin/v2/users/accounts", s.hdrs(), map[string]any{
		"username": opts.Email, "usernameType": "EMAIL",
	})
	if err != nil {
		return "", fmt.Errorf("checkAccount: %w", err)
	}
	s.vlog("checkAccount → %d", r.status)

	// 2) authenticationState → ivt/authState
	r, err = s.postJSON(ctx, susiAuthBase+"/signin/v2/authenticationstate?purpose=signUp", s.hdrs(), map[string]any{
		"username": opts.Email, "usernameType": "EMAIL", "accountType": "individual",
		"pbaPolicy": nil, "extraPbaChecks": false,
	})
	if err != nil {
		return "", fmt.Errorf("authenticationState: %w", err)
	}
	s.vlog("authenticationState → %d ivt=%v state=%v", r.status, s.ivt != "", s.state != "")

	// 3) passwordToken(可能要求 MFA)
	r, err = s.postJSON(ctx, susiAuthBase+"/signin/v2/tokens?credential=password", s.authHdrs(s.hdrs()), map[string]any{
		"username": opts.Email, "usernameType": "EMAIL", "password": opts.Password,
		"accountType": "individual", "rememberMe": true,
	})
	if err != nil {
		return "", fmt.Errorf("passwordToken: %w", err)
	}
	s.vlog("passwordToken → %d %s", r.status, clip(r.body, 160))

	if r.status == 400 {
		// challenge_required → 邮箱 MFA
		if opts.MailCode == nil {
			return "", errors.New("adobe susi: 需要邮箱 MFA 但未提供 MailCode")
		}
		sentAt := time.Now()
		if _, cerr := s.postJSON(ctx, susiAuthBase+"/signin/v3/challenges?purpose=multiFactorAuthentication&factor=email&extendedAuthState=false", s.authHdrs(s.hdrs()), map[string]any{}); cerr != nil {
			return "", fmt.Errorf("sendChallenge: %w", cerr)
		}
		code, cerr := opts.MailCode(ctx, sentAt)
		if cerr != nil {
			return "", fmt.Errorf("mail code: %w", cerr)
		}
		if code == "" {
			return "", errors.New("adobe susi: 邮箱验证码超时")
		}
		req, rerr := http.NewRequestWithContext(ctx, http.MethodPut, susiAuthBase+"/signin/v3/challenges?purpose=multiFactorAuthentication", strings.NewReader(fmt.Sprintf(`{"code":%q}`, code)))
		if rerr != nil {
			return "", rerr
		}
		for k := range s.authHdrs(s.hdrs()) {
			req.Header[k] = s.authHdrs(s.hdrs())[k]
		}
		req.Header.Set("content-type", "application/json")
		r, err = s.do(req)
		if err != nil {
			return "", fmt.Errorf("verifyChallenge: %w", err)
		}
		s.vlog("verifyChallenge → %d", r.status)
		// MFA 过后重打 passwordToken
		r, err = s.postJSON(ctx, susiAuthBase+"/signin/v2/tokens?credential=password", s.authHdrs(s.hdrs()), map[string]any{
			"username": opts.Email, "usernameType": "EMAIL", "password": opts.Password,
			"accountType": "individual", "rememberMe": true,
		})
		if err != nil {
			return "", fmt.Errorf("passwordToken2: %w", err)
		}
		s.vlog("passwordToken2 → %d", r.status)
	}
	if r.json != nil {
		if tk, _ := r.json["token"].(string); tk != "" {
			s.jwt = tk
		}
	}
	if s.jwt == "" {
		return "", fmt.Errorf("adobe susi: passwordToken 未出 JWT(%d %s)", r.status, clip(r.body, 200))
	}

	// 4) imsTokens → imsJwt
	h := s.hdrs()
	h.Set("authorization", "Bearer "+s.jwt)
	r, err = s.postJSON(ctx, susiAuthBase+"/signin/v1/ims/tokens", h, map[string]any{
		"rememberMe": true, "reauthenticate": nil,
	})
	if err != nil {
		return "", fmt.Errorf("imsTokens: %w", err)
	}
	if r.json != nil {
		for _, k := range []string{"token", "access_token", "susi_token"} {
			if tk, _ := r.json[k].(string); tk != "" {
				s.imsJwt = tk
				break
			}
		}
	}
	s.vlog("imsTokens → %d imsJwt=%v", r.status, s.imsJwt != "")

	// 5) fromSusi → cookie jar(ims_sid/aux_sid/s_ims)
	state := mustJSON(map[string]any{
		"name": "access-token-flow", "side": "popup",
		"data": map[string]any{"returnOrigin": "https://firefly.adobe.com", "client_id": susiClientID, "relay": s.relay},
	})
	callback := fmt.Sprintf("%s/ims/adobeid/%s/AdobeID/token?redirect_uri=%s&state=%s&code_challenge_method=plain&use_ms_for_expiry=false",
		susiIMS, susiClientID, url.QueryEscape(susiRedirect), url.QueryEscape(state))
	form := url.Values{
		"remember_me":           {"true"},
		"dctx_id":               {""},
		"deeplink":              {"ssofirst"},
		"callback":              {callback},
		"client_id":             {susiClientID},
		"scope":                 {susiScopeValue},
		"state":                 {state},
		"relay":                 {s.relay},
		"locale":                {opts.Locale},
		"flow_type":             {"token"},
		"puser":                 {opts.Email},
		"idp_flow_type":         {"login"},
		"s_p":                   {"google,apple,facebook,microsoft,line,kakao"},
		"response_type":         {"token"},
		"code_challenge_method": {"plain"},
		"redirect_uri":          {susiRedirect},
		"use_ms_for_expiry":     {"false"},
		"flow":                  {"signIn"},
		"token":                 {firstNonEmpty(s.imsJwt, s.jwt)},
		"probing_results":       {"[0]"},
	}
	fh := http.Header{
		"content-type":  {"application/x-www-form-urlencoded"},
		"cache-control": {"max-age=0"},
		"user-agent":    {susiUA},
		"origin":        {susiAuthBase},
		"referer":       {susiAuthBase + "/"},
	}
	r, err = s.post(ctx, susiAdobeID+"/ims/fromSusi", fh, strings.NewReader(form.Encode()), "")
	if err != nil {
		return "", fmt.Errorf("fromSusi: %w", err)
	}
	s.vlog("fromSusi → %d", r.status)

	// 收 jar 里的 adobe cookie
	return s.jarCookies()
}

// jarCookies 序列化全部 adobe 相关 cookie 为 header 格式。
func (s *susiSession) jarCookies() (string, error) {
	u, _ := url.Parse("https://www.adobe.com/")
	var sb strings.Builder
	seen := map[string]bool{}
	for _, c := range s.hc.Jar.Cookies(u) {
		if seen[c.Name] {
			continue
		}
		seen[c.Name] = true
		sb.WriteString(c.Name)
		sb.WriteByte('=')
		sb.WriteString(c.Value)
		sb.WriteString("; ")
	}
	// 补上其他子域里可能独立存的(ims_sid 之类 jar 按 domain 分桶)
	for _, host := range []string{
		"https://auth.services.adobe.com/",
		"https://adobeid-na1.services.adobe.com/",
		"https://ims-na1.adobelogin.com/",
	} {
		u2, _ := url.Parse(host)
		for _, c := range s.hc.Jar.Cookies(u2) {
			if seen[c.Name] {
				continue
			}
			seen[c.Name] = true
			sb.WriteString(c.Name)
			sb.WriteByte('=')
			sb.WriteString(c.Value)
			sb.WriteString("; ")
		}
	}
	cookie := strings.TrimSpace(sb.String())
	if !strings.Contains(cookie, "ims_sid=") {
		return "", errors.New("adobe susi: 登录后没有 ims_sid —— 会话未建立")
	}
	return cookie, nil
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func firstNonEmpty(v ...string) string {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

// CredCookie 凭据行 → 可用 cookie。susi|e|p|c|r|cookie 取最后一段;
// 没有 cookie 段或纯 cookie 行原样返回。
func CredCookie(cred string) string {
	cred = strings.TrimSpace(cred)
	if !strings.HasPrefix(cred, "susi|") {
		return cred
	}
	parts := strings.Split(cred, "|")
	if len(parts) >= 6 && strings.Contains(parts[5], "ims_sid=") {
		return parts[5]
	}
	return ""
}
