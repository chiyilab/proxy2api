package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// YesCaptcha 打码（引擎验证过能过 Flow 的类型：RecaptchaV3TaskProxylessM1S9）。
// Flow 的 reCAPTCHA 评分对求解渠道敏感，CapMonster 的 v3 token 常被判低分。
type YesCaptcha struct {
	APIKey   string
	BaseURL  string
	SiteKey  string
	PageURL  string
	MinScore float64
	UA       string
	// Proxy 统一出口：socks5://user:pass@host:port，交给打码服务用同一条线路求解
	Proxy string
	HTTP  *http.Client
}

// parseCaptchaProxy 把代理 URL 拆成打码服务要的字段。
func parseCaptchaProxy(raw string) (proxyType, addr string, port int, login, pass string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", "", 0, "", "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "socks5" || scheme == "socks5h" {
		proxyType = "socks5"
	} else {
		proxyType = "http"
	}
	addr = u.Hostname()
	p, _ := strconv.Atoi(u.Port())
	if p == 0 {
		return "", "", 0, "", "", false
	}
	if u.User != nil {
		login = u.User.Username()
		pass, _ = u.User.Password()
	}
	return proxyType, addr, p, login, pass, true
}

// NewYesCaptcha 构造一个 YesCaptcha 求解器。
func NewYesCaptcha(apiKey string) *YesCaptcha {
	return &YesCaptcha{
		APIKey:   apiKey,
		BaseURL:  "https://api.yescaptcha.com",
		SiteKey:  "6LdsFiUsAAAAAIjVDZcuLhaHiDn5nnHVXVRQGeMV",
		MinScore: 0.9,
		HTTP:     &http.Client{Timeout: 150 * time.Second},
	}
}

// Solve 提交并轮询，返回 token 与 UA。
func (y *YesCaptcha) Solve(ctx context.Context, action string) (string, string, error) {
	if strings.TrimSpace(y.APIKey) == "" {
		return "", "", errors.New("yescaptcha: 未配置 key")
	}
	// 统一出口：把请求用的同一个代理交给打码服务，token 与请求同 IP，
	// 否则 reCAPTCHA 会因出口不一致判 UNUSUAL_ACTIVITY。
	task := map[string]any{
		"type":       "RecaptchaV3TaskProxylessM1S9",
		"websiteURL": y.PageURL,
		"websiteKey": y.SiteKey,
		"pageAction": action,
		"minScore":   y.MinScore,
	}
	if p := strings.TrimSpace(y.Proxy); p != "" {
		if pt, addr, port, login, pass, ok := parseCaptchaProxy(p); ok {
			task["type"] = "RecaptchaV3TaskM1S9"
			task["proxyType"] = pt
			task["proxyAddress"] = addr
			task["proxyPort"] = port
			if login != "" {
				task["proxyLogin"] = login
				task["proxyPassword"] = pass
			}
		}
	}
	create := map[string]any{
		"clientKey": y.APIKey,
		"task":      task,
	}
	var created struct {
		ErrorID  int    `json:"errorId"`
		ErrorDesc string `json:"errorDescription"`
		TaskID    string `json:"taskId"`
	}
	if err := y.post(ctx, "/createTask", create, &created); err != nil {
		return "", "", err
	}
	taskID := created.TaskID
	if created.ErrorID != 0 || taskID == "" {
		return "", "", fmt.Errorf("yescaptcha createTask: %s", created.ErrorDesc)
	}
	deadline := time.Now().Add(150 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
		var res struct {
			ErrorID    int    `json:"errorId"`
			ErrorDesc  string `json:"errorDescription"`
			Status     string `json:"status"`
			Solution   struct {
				GRecaptchaResponse string `json:"gRecaptchaResponse"`
				UserAgent          string `json:"userAgent"`
			} `json:"solution"`
		}
		if err := y.post(ctx, "/getTaskResult", map[string]any{"clientKey": y.APIKey, "taskId": taskID}, &res); err != nil {
			continue
		}
		if res.ErrorID != 0 {
			return "", "", fmt.Errorf("yescaptcha getTaskResult: %s", res.ErrorDesc)
		}
		if res.Status == "ready" && res.Solution.GRecaptchaResponse != "" {
			ua := res.Solution.UserAgent
			if ua == "" {
				ua = y.UA
			}
			return res.Solution.GRecaptchaResponse, ua, nil
		}
	}
	return "", "", errors.New("yescaptcha: 求解超时")
}

func (y *YesCaptcha) post(ctx context.Context, path string, body any, out any) error {
	buf, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, y.BaseURL+path, bytes.NewReader(buf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := y.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return json.Unmarshal(raw, out)
}

// SetPageURL 由调用方注入当前项目页地址（reCAPTCHA 绑定 URL）。
func (x *YesCaptcha) SetPageURL(u string) { x.PageURL = u }
