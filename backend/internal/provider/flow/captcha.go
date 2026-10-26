package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// CaptchaSolver 生成 Flow 生成接口需要的 reCAPTCHA v3 token。
// Flow 的 reCAPTCHA 会校验 UA 一致性：token 必须和发起请求的 UA 一起使用，
// 否则上游返回 PUBLIC_ERROR_UNUSUAL_ACTIVITY。
type CaptchaSolver interface {
	Solve(ctx context.Context, action string) (token, userAgent string, err error)
}

// CapMonster 走 createTask / getTaskResult（type=RecaptchaV3TaskProxyless）。
// 带 Proxy 时改用 RecaptchaV3Task（走代理解）：Flow 的 reCAPTCHA v3 会把 token
// 和出口 IP 关联，打码 IP 与后续请求 IP 不一致会被判 [3]。
type CapMonster struct {
	APIKey   string
	BaseURL  string
	SiteKey  string
	PageURL  string
	MinScore float64
	Proxy    string // host:port 或 host:port:user:pass
	HTTP     *http.Client
}

const (
	flowRecaptchaSiteKey = "6LdsFiUsAAAAAIjVDZcuLhaHiDn5nnHVXVRQGeMV"
	flowPageURL          = "https://flow.google.com/"
)

// NewCapMonster 用系统设置里的 key 构造打码器。
func NewCapMonster(apiKey, baseURL string) *CapMonster {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.capmonster.cloud"
	}
	return &CapMonster{
		APIKey:   strings.TrimSpace(apiKey),
		BaseURL:  strings.TrimRight(baseURL, "/"),
		SiteKey:  flowRecaptchaSiteKey,
		PageURL:  flowPageURL,
		MinScore: 0.9,
		HTTP:     &http.Client{Timeout: 120 * time.Second},
	}
}

func (c *CapMonster) Solve(ctx context.Context, action string) (string, string, error) {
	if c.APIKey == "" {
		return "", "", errors.New("capmonster: 未配置 api key")
	}
	if strings.TrimSpace(action) == "" {
		action = "VIDEO_GENERATION"
	}
	taskType := "RecaptchaV3TaskProxyless"
	task := map[string]any{
		"type":       taskType,
		"websiteURL": c.PageURL,
		"websiteKey": c.SiteKey,
		"pageAction": action,
		"minScore":   c.MinScore,
	}
	if proxy := strings.TrimSpace(c.Proxy); proxy != "" {
		task["type"] = "RecaptchaV3Task"
		task["proxy"] = proxy
	}
	create := map[string]any{
		"clientKey": c.APIKey,
		"task":      task,
	}
	var created struct {
		TaskID   int64  `json:"taskId"`
		ErrorID  int    `json:"errorId"`
		ErrorMsg string `json:"errorDescription"`
	}
	if err := c.post(ctx, "/createTask", create, &created); err != nil {
		return "", "", err
	}
	if created.ErrorID != 0 || created.TaskID == 0 {
		return "", "", fmt.Errorf("capmonster createTask: %s", created.ErrorMsg)
	}
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
		var res struct {
			Status   string `json:"status"`
			ErrorID  int    `json:"errorId"`
			ErrorMsg string `json:"errorDescription"`
			Solution struct {
				Token string `json:"gRecaptchaResponse"`
				UA    string `json:"userAgent"`
			} `json:"solution"`
		}
		if err := c.post(ctx, "/getTaskResult", map[string]any{"clientKey": c.APIKey, "taskId": created.TaskID}, &res); err != nil {
			return "", "", err
		}
		if res.ErrorID != 0 {
			return "", "", fmt.Errorf("capmonster getTaskResult: %s", res.ErrorMsg)
		}
		if strings.EqualFold(res.Status, "ready") && res.Solution.Token != "" {
			return res.Solution.Token, res.Solution.UA, nil
		}
	}
	return "", "", errors.New("capmonster: 打码超时")
}

func (c *CapMonster) post(ctx context.Context, path string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("capmonster %s: HTTP %d %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return json.Unmarshal(raw, out)
}
