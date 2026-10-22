package adobe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// OutlookMail —— Outlook 收件箱读验证码(MSA refresh_token → REST v2.0)。
// 账号格式 email----pw----client_id----refresh_token 的后两段喂这里。
type OutlookMail struct {
	Email        string
	ClientID     string
	RefreshToken string
	Proxy        string

	mu   sync.Mutex
	at   string
	atTo time.Time
	seen map[string]bool
}

func (m *OutlookMail) accessToken(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.at != "" && time.Now().Before(m.atTo) {
		return m.at, nil
	}
	form := url.Values{
		"client_id":     {m.ClientID},
		"grant_type":    {"refresh_token"},
		"refresh_token": {m.RefreshToken},
		"scope":         {"https://outlook.office.com/IMAP.AccessAsUser.All https://outlook.office.com/POP.AccessAsUser.All https://outlook.office.com/SMTP.Send offline_access"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://login.microsoftonline.com/consumers/oauth2/v2.0/token",
		strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	resp, err := outlookClient(ctx, m.Proxy).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var j struct {
		AccessToken      string `json:"access_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if json.Unmarshal(raw, &j) != nil || j.AccessToken == "" {
		return "", fmt.Errorf("ms token refresh %d: %s", resp.StatusCode, clip(raw, 200))
	}
	m.at, m.atTo = j.AccessToken, time.Now().Add(50*time.Minute)
	return m.at, nil
}

type outlookMsg struct {
	ID               string `json:"Id"`
	Subject          string `json:"Subject"`
	ReceivedDateTime string `json:"ReceivedDateTime"`
	BodyPreview      string `json:"BodyPreview"`
	Body             struct {
		Content string `json:"Content"`
	} `json:"Body"`
	From struct {
		EmailAddress struct {
			Address string `json:"Address"`
		} `json:"EmailAddress"`
	} `json:"From"`
}

func (m *OutlookMail) recentMessages(ctx context.Context) ([]outlookMsg, error) {
	at, err := m.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://outlook.office.com/api/v2.0/me/messages?$top=10&$select=Subject,From,ReceivedDateTime,BodyPreview,Body", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("authorization", "Bearer "+at)
	resp, err := outlookClient(ctx, m.Proxy).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var j struct {
		Value []outlookMsg `json:"value"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(raw, &j) != nil {
		return nil, fmt.Errorf("outlook messages %d: %s", resp.StatusCode, clip(raw, 200))
	}
	return j.Value, nil
}

var codeRe = regexp.MustCompile(`\b(\d{6})\b`)
var codeSubjectRe = regexp.MustCompile(`(?i)code|verif|确认|確認|验证|コード`)

// PollAdobeCode 轮询 Adobe 验证码 —— sinceMs 之后、发件人含 adobe、标题像验证码的邮件。
func (m *OutlookMail) PollAdobeCode(ctx context.Context, since time.Time, timeout time.Duration, log func(string)) (string, error) {
	if m.seen == nil {
		m.seen = map[string]bool{}
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		msgs, err := m.recentMessages(ctx)
		if err == nil {
			for _, msg := range msgs {
				from := strings.ToLower(msg.From.EmailAddress.Address)
				if !strings.Contains(from, "adobe") {
					continue
				}
				ts, _ := time.Parse(time.RFC3339, msg.ReceivedDateTime)
				if ts.Before(since) {
					continue
				}
				id := msg.ID
				if id == "" {
					id = msg.ReceivedDateTime + msg.Subject
				}
				if m.seen[id] {
					continue
				}
				m.seen[id] = true
				code := extractAdobeCode(msg)
				if log != nil {
					log(fmt.Sprintf("mail: %.40s | code=%s", msg.Subject, firstNonEmpty(code, "none")))
				}
				if code != "" && codeSubjectRe.MatchString(msg.Subject) {
					return code, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	return "", nil
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

// extractAdobeCode 剥 HTML 后优先锚定 "確認用コード/confirmation code" 之后的 6 位数。
func extractAdobeCode(m outlookMsg) string {
	text := htmlTagRe.ReplaceAllString(m.Body.Content+" "+m.BodyPreview, " ")
	for _, anchor := range []string{"確認用コード", "confirmation code", "verification code", "验证码", "コードは"} {
		if i := strings.Index(strings.ToLower(text), strings.ToLower(anchor)); i >= 0 {
			if mm := codeRe.FindStringSubmatch(text[i+len(anchor):]); len(mm) > 0 && mm[1] != "000000" {
				return mm[1]
			}
		}
	}
	for _, mm := range codeRe.FindAllStringSubmatch(text, -1) {
		if mm[1] != "000000" {
			return mm[1]
		}
	}
	return ""
}

func outlookClient(ctx context.Context, proxy string) *http.Client {
	tr := &http.Transport{}
	if proxy != "" {
		if u, err := url.Parse(proxy); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	return &http.Client{Transport: tr, Timeout: 45 * time.Second}
}
