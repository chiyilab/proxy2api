// mailapi.pro 收码邮箱：取码地址形如 https://www.mailapi.pro/api/key=XXX，
// 一个地址绑定一个邮箱，返回最近一小时内的验证码/安全登录链接。
// iCloud 邮箱走这里（无 Graph 凭据）；local+N 裂变别名落同一收件箱，同一地址通用。
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MailapiFetcher 一条 mailapi 取码地址的客户端（实现 mailboxFetcher）。
type MailapiFetcher struct {
	Endpoint string
	Proxy    string

	hc *http.Client

	Logf func(string, ...any)
}

// NewMailapiFetcher 构造 mailapi 取码客户端；endpoint 允许整段 URL 或裸 key。
func NewMailapiFetcher(endpoint, proxy string, logf func(string, ...any)) *MailapiFetcher {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	endpoint = strings.TrimSpace(endpoint)
	if endpoint != "" && !strings.Contains(endpoint, "://") {
		endpoint = "https://www.mailapi.pro/api/key=" + endpoint
	}
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if strings.TrimSpace(proxy) != "" {
		if u, err := url.Parse(proxy); err == nil {
			tr.Proxy = func(*http.Request) (*url.URL, error) { return u, nil }
		}
	}
	return &MailapiFetcher{
		Endpoint: endpoint, Proxy: proxy,
		hc: &http.Client{Timeout: 30 * time.Second, Transport: tr}, Logf: logf,
	}
}

func (f *MailapiFetcher) logf(format string, args ...any) { f.Logf(format, args...) }

// mailapiResp 取码地址返回体：success 时 code/login_url 二选一。
type mailapiResp struct {
	Success    bool   `json:"success"`
	Code       string `json:"code"`
	Type       string `json:"type"`
	LoginURL   string `json:"login_url"`
	Email      string `json:"email"`
	Message    string `json:"message"`
	ReceivedAt any    `json:"received_at"`
	StoredAt   any    `json:"stored_at"`
}

func (f *MailapiFetcher) fetch(ctx context.Context) (*mailapiResp, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.Endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mailapi 网络错误: %w", err)
	}
	defer resp.Body.Close()
	var d mailapiResp
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
		return nil, fmt.Errorf("mailapi 响应不是 JSON: %w", err)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("mailapi HTTP %d: %s", resp.StatusCode, d.Message)
	}
	// tibosb.asia 类接口空码用 "no_code" 字面量而非空串。
	if strings.EqualFold(strings.TrimSpace(d.Code), "no_code") {
		d.Code = ""
	}
	return &d, nil
}

// Verify 地址可用性：返回体带 success/email/message 任一字段即有效。
// tibosb 无码时是 success=false+"暂未收到验证码"（message 非空）；
// mailapi.pro 地址错配时回 {"detail":"取码地址无效"}（三字段全空）。
func (f *MailapiFetcher) Verify(ctx context.Context) error {
	d, err := f.fetch(ctx)
	if err != nil {
		return err
	}
	if !d.Success && strings.TrimSpace(d.Email) == "" && strings.TrimSpace(d.Message) == "" {
		return fmt.Errorf("mailapi 取码地址无效")
	}
	return nil
}

// parseMailapiTime 容忍 received_at/stored_at 的三种形态：RFC3339、
// "2006-01-02 15:04:05"、unix 秒。解析失败返回零值（调用方按"无法判断新旧"处理）。
func parseMailapiTime(v any) time.Time {
	switch t := v.(type) {
	case string:
		if ts, err := time.Parse(time.RFC3339, t); err == nil {
			return ts
		}
		if ts, err := time.ParseInLocation("2006-01-02 15:04:05", t, time.Local); err == nil {
			return ts
		}
	case float64:
		if t > 1e12 {
			return time.UnixMilli(int64(t))
		}
		if t > 0 {
			return time.Unix(int64(t), 0)
		}
	}
	return time.Time{}
}

// fresh 该封取码是否属于本轮（在 since 之后到达）。时间缺失/解析不出时放行——
// 取码地址只回最近一小时内的码，旧码风险本来就被上游窗口限制住了。
func (d *mailapiResp) fresh(since time.Time) bool {
	for _, v := range []any{d.ReceivedAt, d.StoredAt} {
		if t := parseMailapiTime(v); !t.IsZero() {
			return !t.Before(since.Add(-60 * time.Second))
		}
	}
	return true
}

// WaitForCode 轮询取码地址直到 success 且 code 非空。
func (f *MailapiFetcher) WaitForCode(ctx context.Context, _ string, _ int, since time.Time, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		d, err := f.fetch(ctx)
		if err != nil {
			lastErr = err
		} else if d.Success && strings.TrimSpace(d.Code) != "" && d.fresh(since) {
			f.logf("mailapi: 取码=%s | 邮箱=%s", strings.TrimSpace(d.Code), d.Email)
			return strings.TrimSpace(d.Code), nil
		}
		if time.Now().After(deadline) {
			if lastErr != nil {
				return "", fmt.Errorf("mailapi 收码超时(%s)，邮件查询失败: %w", timeout, lastErr)
			}
			return "", fmt.Errorf("mailapi 收码超时(%s)", timeout)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(8 * time.Second):
		}
	}
}

// WaitForLink 轮询取码地址直到 success 且 login_url 非空。
func (f *MailapiFetcher) WaitForLink(ctx context.Context, _ string, since time.Time, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		d, err := f.fetch(ctx)
		if err != nil {
			lastErr = err
		} else if d.Success && strings.TrimSpace(d.LoginURL) != "" && d.fresh(since) {
			return html.UnescapeString(strings.TrimSpace(d.LoginURL)), nil
		}
		if time.Now().After(deadline) {
			if lastErr != nil {
				return "", fmt.Errorf("mailapi 收链接超时(%s)，邮件查询失败: %w", timeout, lastErr)
			}
			return "", fmt.Errorf("mailapi 收链接超时(%s)", timeout)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(8 * time.Second):
		}
	}
}

// Summaries mailapi 只暴露"最近一封取码邮件"，合成一条伪邮件头部给取件弹窗。
func (f *MailapiFetcher) Summaries(ctx context.Context) ([]MailSummary, error) {
	d, err := f.fetch(ctx)
	if err != nil {
		return nil, err
	}
	if !d.Success && strings.TrimSpace(d.Email) == "" {
		return []MailSummary{}, nil
	}
	subject := "最新验证码 / 安全登录链接"
	if !d.Success {
		subject = "暂无新验证码：" + d.Message
	}
	received := ""
	if t := parseMailapiTime(d.ReceivedAt); !t.IsZero() {
		received = t.Format(time.RFC3339)
	} else if t := parseMailapiTime(d.StoredAt); !t.IsZero() {
		received = t.Format(time.RFC3339)
	}
	return []MailSummary{{
		ID: "latest", From: "mailapi.pro", FromName: "mailapi",
		Subject: subject, ReceivedAt: received,
	}}, nil
}

// GetBody 把最近一次取码原始响应直接展示（mailapi 不给邮件正文）。
func (f *MailapiFetcher) GetBody(ctx context.Context, _ string) (string, error) {
	d, err := f.fetch(ctx)
	if err != nil {
		return "", err
	}
	b, _ := json.MarshalIndent(d, "", "  ")
	return "<pre style=\"white-space:pre-wrap;font:13px/1.6 monospace;padding:16px\">" +
		strings.ReplaceAll(strings.ReplaceAll(string(b), "&", "&amp;"), "<", "&lt;") + "</pre>", nil
}
