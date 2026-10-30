// Outlook 邮箱取码（Microsoft Graph API）——注册机收码与邮箱取件共用。
// 凭据与 varymail/chatgpt-register 对齐：email + client_id + refresh_token。
// 换 access_token 用 scope=.default（按 RT 已授权权限换取，避免 AADSTS70000）；
// 收件查 Inbox + JunkEmail 两个文件夹（参考 chatgpt-register mailfetch/outlook.go）。
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	msTokenURL   = "https://login.microsoftonline.com/common/oauth2/v2.0/token"
	msGraphScope = "https://graph.microsoft.com/.default"
	msGraphBase  = "https://graph.microsoft.com/v1.0"
)

// graphGate 全局 Graph 请求闸门：MSA Graph 对单 IP 节流很凶（持续 503），
// 所有邮箱的取件轮询共享一个 ~2 req/s 的令牌桶（容量 4 允许小突发）。
var graphTokens = make(chan struct{}, 4)

func init() {
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		for range t.C {
			select {
			case graphTokens <- struct{}{}:
			default:
			}
		}
	}()
}

func graphWait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-graphTokens:
		return nil
	}
}

// graphErr 带 HTTP 状态的 Graph 错误（429/503 退避需要状态码与 Retry-After）。
type graphErr struct {
	Where      string
	Status     int
	RetryAfter time.Duration
}

func (e *graphErr) Error() string {
	return fmt.Sprintf("graph %s HTTP %d", e.Where, e.Status)
}

// OutlookFetcher 一条 Outlook 邮箱的 Graph 取件客户端（token 内存缓存，可复用）。
type OutlookFetcher struct {
	Email        string
	ClientID     string
	RefreshToken string
	Proxy        string

	hc     *http.Client
	tokMu  sync.Mutex
	tok    string
	tokExp time.Time

	Logf func(string, ...any)
}

// NewOutlookFetcher 构造取件客户端；proxy 空=直连。
func NewOutlookFetcher(email, clientID, refreshToken, proxy string, logf func(string, ...any)) *OutlookFetcher {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if strings.TrimSpace(proxy) != "" {
		u, err := url.Parse(proxy)
		if err == nil {
			tr.Proxy = func(*http.Request) (*url.URL, error) { return u, nil }
		}
	}
	return &OutlookFetcher{
		Email: email, ClientID: clientID, RefreshToken: refreshToken, Proxy: proxy,
		hc: &http.Client{Timeout: 30 * time.Second, Transport: tr}, Logf: logf,
	}
}

func (f *OutlookFetcher) logf(format string, args ...any) { f.Logf(format, args...) }

// accessToken 刷换 access_token（缓存至过期前 60s）。
func (f *OutlookFetcher) accessToken(ctx context.Context) (string, error) {
	f.tokMu.Lock()
	defer f.tokMu.Unlock()
	if f.tok != "" && time.Now().Before(f.tokExp.Add(-60*time.Second)) {
		return f.tok, nil
	}
	form := url.Values{"client_id": {f.ClientID}, "refresh_token": {f.RefreshToken},
		"grant_type": {"refresh_token"}, "scope": {msGraphScope}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, msTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := f.hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("ms token 网络错误: %w", err)
	}
	defer resp.Body.Close()
	var d struct {
		AccessToken      string `json:"access_token"`
		ExpiresIn        int64  `json:"expires_in"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&d)
	if d.AccessToken == "" {
		return "", fmt.Errorf("ms token 失效(%s): %s", d.Error, d.ErrorDescription)
	}
	f.tok = d.AccessToken
	f.tokExp = time.Now().Add(time.Duration(d.ExpiresIn) * time.Second)
	return f.tok, nil
}

// Verify 校验凭据可用（换一次 token）。
func (f *OutlookFetcher) Verify(ctx context.Context) error {
	_, err := f.accessToken(ctx)
	return err
}

type msMail struct {
	ID         string `json:"id"`
	Subject    string `json:"subject"`
	ReceivedDT string `json:"receivedDateTime"`
	From       struct {
		EmailAddress struct {
			Address string `json:"address"`
		} `json:"emailAddress"`
	} `json:"from"`
	Body struct {
		Content     string `json:"content"`
		ContentType string `json:"contentType"`
	} `json:"body"`
}

// listFolder 拉一个文件夹最近 mailTop 封（含正文，一次请求拿全）。
func (f *OutlookFetcher) listFolder(ctx context.Context, folder string) ([]msMail, error) {
	if err := graphWait(ctx); err != nil {
		return nil, err
	}
	tok, err := f.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	path := "/me/messages"
	if folder == "junkemail" {
		path = "/me/mailFolders/junkemail/messages"
	}
	q := url.Values{}
	q.Set("$top", "10")
	q.Set("$select", "id,subject,from,receivedDateTime,body")
	q.Set("$orderby", "receivedDateTime desc")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, msGraphBase+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := f.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		ge := &graphErr{Where: folder, Status: resp.StatusCode}
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			var secs int
			if _, err := fmt.Sscanf(ra, "%d", &secs); err == nil && secs > 0 {
				ge.RetryAfter = time.Duration(secs) * time.Second
			}
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16)) //nolint:errcheck
		return nil, ge
	}
	var d struct {
		Value []msMail `json:"value"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&d)
	return d.Value, nil
}

// msHTMLEntityRe / msTagRe / msStyleBlockRe 用于把 HTML 邮件正文降级为可见文本，
// 否则 CSS/@font-face 里的数字会被误当成验证码（实测取到 202123 导致验码 401）。
var (
	msStyleBlockRe = regexp.MustCompile(`(?is)<(style|script|head)[^>]*>.*?</(style|script|head)>`)
	msTagRe        = regexp.MustCompile(`(?s)<[^>]*>`)
)

// msCodeNearRe 邮件正文的精确取码模式（实测文案：
// "Enter this temporary verification code to continue: 396030"）。
var msCodeNearRe = regexp.MustCompile(`(?i)code[^0-9]{0,40}([0-9]{6})`)

// sillyCode 明显的假码（全同数字，如 CSS/占位里的 000000）。
// 注意：不按长度判死——listenhub 等渠道是 4 位码，len<6 的守门会误杀全部。
func sillyCode(c string) bool {
	if c == "" {
		return true
	}
	allSame := true
	for i := 1; i < len(c); i++ {
		if c[i] != c[0] {
			allSame = false
			break
		}
	}
	return allSame
}

func stripHTMLForCode(s string) string {
	s = msStyleBlockRe.ReplaceAllString(s, " ")
	s = msTagRe.ReplaceAllString(s, " ")
	return s
}

var msDigitsRe = map[int]*regexp.Regexp{}

func digitsRe(n int) *regexp.Regexp {
	if re, ok := msDigitsRe[n]; ok {
		return re
	}
	// RE2 无 lookbehind：前后非数字定界（"12026" 不会切出 "2026"）
	re := regexp.MustCompile(fmt.Sprintf(`(?:^|[^0-9])([0-9]{%d})(?:[^0-9]|$)`, n))
	msDigitsRe[n] = re
	return re
}

// WaitForCode 轮询 Inbox+Junk：等一封发件人/主题含 hint 的邮件，提 n 位验证码。
// 节流（429/503）时按 Retry-After/指数退避放慢，避免节流期间继续打 Graph。
func (f *OutlookFetcher) WaitForCode(ctx context.Context, hint string, digits int, since time.Time, timeout time.Duration) (string, error) {
	if digits < 1 {
		digits = 6
	}
	re := digitsRe(digits)
	deadline := time.Now().Add(timeout)
	var lastErr error
	queries := 0
	consecFails := 0
	var backoff time.Duration // 节流退避：10s 起步翻倍，封顶 60s
	loggedThrottle := false
	for {
		for _, folder := range []string{"", "junkemail"} {
			msgs, err := f.listFolder(ctx, folder)
			if err != nil {
				lastErr = err
				queries++
				consecFails++
				if ge, ok := err.(*graphErr); ok && (ge.Status == 429 || ge.Status == 503) {
					b := ge.RetryAfter
					if b < 10*time.Second {
						b = 10 * time.Second
					} else if b > 60*time.Second {
						b = 60 * time.Second
					}
					if backoff = time.Duration(float64(b) * 1.5); backoff > 60*time.Second {
						backoff = 60 * time.Second
					}
					if !loggedThrottle {
						f.logf("outlook: Graph 节流(HTTP %d)，退避 %s 后重试", ge.Status, backoff)
						loggedThrottle = true
					}
				} else if consecFails <= 2 || consecFails%5 == 0 {
					f.logf("outlook: %s 查询失败: %v", folderName(folder), err)
				}
				continue
			}
			consecFails = 0
			backoff = 0
			loggedThrottle = false
			queries++
			for _, m := range msgs {
				t, _ := time.Parse(time.RFC3339, m.ReceivedDT)
				// 容差仅 5s：90s 容差会把上一轮旧码捞出来，导致"验旧码失败→重发"循环（一轮发多封）
				if t.Before(since.Add(-5 * time.Second)) {
					continue
				}
				text := strings.ToLower(m.Subject + " " + m.From.EmailAddress.Address)
				if hint != "" && !strings.Contains(text, strings.ToLower(hint)) {
					continue
				}
				if mm := re.FindStringSubmatch(m.Subject); len(mm) > 1 {
					f.logf("outlook: 主题取码=%s | 主题=%s", mm[1], truncate(m.Subject, 80))
					return mm[1], nil
				}
				// 剥离 HTML/CSS 后在可见文本里取码：
				// 先用精确模式（code ... : 123456），再用通用 6 位数字（排除全同假码）
				plain := stripHTMLForCode(m.Body.Content)
				if mm := msCodeNearRe.FindStringSubmatch(plain); len(mm) > 1 && !sillyCode(mm[1]) {
					f.logf("outlook: 取码(精确)=%s | 主题=%s", mm[1], truncate(m.Subject, 60))
					return mm[1], nil
				}
				if mm := re.FindStringSubmatch(plain); len(mm) > 1 && !sillyCode(mm[1]) {
					f.logf("outlook: 取码(通用)=%s | 主题=%s | 文本片段=%s", mm[1], truncate(m.Subject, 60),
						truncate(strings.Join(strings.Fields(plain), " "), 140))
					return mm[1], nil
				}
				if mm := msCodeNearRe.FindStringSubmatch(m.Body.Content); len(mm) > 1 && !sillyCode(mm[1]) {
					f.logf("outlook: 取码(原始HTML精确)=%s", mm[1])
					return mm[1], nil
				}
				f.logf("outlook: 本封未取到有效码（主题=%s，plain_len=%d，4位候选=%v）", truncate(m.Subject, 60), len(plain), re.FindAllStringSubmatch(plain, 3))
			}
		}
		if time.Now().After(deadline) {
			// 查询全程失败时把真实错误带出来（否则只报超时无法定位）
			if lastErr != nil && queries <= 2 {
				return "", fmt.Errorf("outlook 收码超时(%s)，邮件查询失败: %w", timeout, lastErr)
			}
			return "", fmt.Errorf("outlook 收码超时(%s)（共查询 %d 次，末次错误: %v）", timeout, queries, lastErr)
		}
		wait := 6 * time.Second
		if backoff > wait {
			wait = backoff
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(wait):
		}
	}
}

var msLinkRe = regexp.MustCompile(`https://[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]+`)

// WaitForLink 轮询 Inbox+Junk：等一封 hint 邮件，返回正文里的魔法链接
// （优先含 callback/token 的）。
func (f *OutlookFetcher) WaitForLink(ctx context.Context, hint string, since time.Time, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	var backoff time.Duration
	for {
		for _, folder := range []string{"", "junkemail"} {
			msgs, err := f.listFolder(ctx, folder)
			if err != nil {
				if ge, ok := err.(*graphErr); ok && (ge.Status == 429 || ge.Status == 503) && backoff < 60*time.Second {
					backoff = 30 * time.Second
					if ge.RetryAfter > backoff {
						backoff = ge.RetryAfter
					}
				}
				f.logf("outlook: %s 查询失败: %v", folderName(folder), err)
				continue
			}
			backoff = 0
			for _, m := range msgs {
				t, _ := time.Parse(time.RFC3339, m.ReceivedDT)
				if t.Before(since.Add(-5 * time.Second)) {
					continue
				}
				from := strings.ToLower(m.From.EmailAddress.Address + " " + m.Subject)
				if hint != "" && !strings.Contains(from, strings.ToLower(hint)) {
					continue
				}
				for _, u := range msLinkRe.FindAllString(m.Body.Content, -1) {
					u = html.UnescapeString(strings.TrimRight(u, ".,);>\"'"))
					if strings.Contains(u, "callback") || strings.Contains(u, "token") {
						return u, nil
					}
				}
				if mm := msLinkRe.FindString(m.Body.Content); mm != "" {
					return html.UnescapeString(strings.TrimRight(mm, ".,);>\"'")), nil
				}
			}
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("outlook 收链接超时(%s)", timeout)
		}
		wait := 6 * time.Second
		if backoff > wait {
			wait = backoff
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(wait):
		}
	}
}

func folderName(f string) string {
	if f == "" {
		return "Inbox"
	}
	return f
}

// ListRecent 返回最近邮件头部（取件弹窗用：Inbox+Junk 合并，时间倒序）。
func (f *OutlookFetcher) ListRecent(ctx context.Context) ([]msMail, error) {
	var all []msMail
	for _, folder := range []string{"", "junkemail"} {
		msgs, err := f.listFolder(ctx, folder)
		if err != nil {
			return nil, err
		}
		all = append(all, msgs...)
	}
	// 时间倒序（新在前）
	for i := 1; i < len(all); i++ {
		for j := i; j > 0; j-- {
			tj, _ := time.Parse(time.RFC3339, all[j].ReceivedDT)
			tj1, _ := time.Parse(time.RFC3339, all[j-1].ReceivedDT)
			if tj.After(tj1) {
				all[j], all[j-1] = all[j-1], all[j]
			} else {
				break
			}
		}
	}
	if len(all) > 30 {
		all = all[:30]
	}
	return all, nil
}

// GetBody 按消息 ID 拉正文（HTML 优先；纯文本包一层 <pre>）。
func (f *OutlookFetcher) GetBody(ctx context.Context, msgID string) (string, error) {
	if err := graphWait(ctx); err != nil {
		return "", err
	}
	tok, err := f.accessToken(ctx)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		msGraphBase+"/me/messages/"+url.PathEscape(msgID)+"?$select=subject,body", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := f.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", &graphErr{Where: "message", Status: resp.StatusCode}
	}
	var d struct {
		Body struct {
			Content     string `json:"content"`
			ContentType string `json:"contentType"`
		} `json:"body"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&d)
	if strings.EqualFold(d.Body.ContentType, "html") {
		return d.Body.Content, nil
	}
	return "<pre style=\"white-space:pre-wrap;font:13px/1.6 monospace;padding:16px\">" +
		strings.ReplaceAll(strings.ReplaceAll(d.Body.Content, "&", "&amp;"), "<", "&lt;") + "</pre>", nil
}

// mailboxFetcher 邮箱取件/收码最小切面：Graph（OutlookFetcher）与
// mailapi.pro 取码地址（MailapiFetcher）共用，注册与取件弹窗都走它。
type mailboxFetcher interface {
	Verify(ctx context.Context) error
	Summaries(ctx context.Context) ([]MailSummary, error)
	GetBody(ctx context.Context, msgID string) (string, error)
	WaitForCode(ctx context.Context, hint string, digits int, since time.Time, timeout time.Duration) (string, error)
	WaitForLink(ctx context.Context, hint string, since time.Time, timeout time.Duration) (string, error)
}

// MailSummary 取件弹窗的邮件头部。
type MailSummary struct {
	ID         string `json:"id"`
	From       string `json:"from"`
	FromName   string `json:"fromName"`
	Subject    string `json:"subject"`
	ReceivedAt string `json:"receivedAt"`
}

// Summaries 转弹窗视图。
func (f *OutlookFetcher) Summaries(ctx context.Context) ([]MailSummary, error) {
	msgs, err := f.ListRecent(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MailSummary, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, MailSummary{
			ID: m.ID, From: m.From.EmailAddress.Address,
			Subject: m.Subject, ReceivedAt: m.ReceivedDT,
		})
	}
	return out, nil
}
