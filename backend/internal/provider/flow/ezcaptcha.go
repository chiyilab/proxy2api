package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// EZCaptcha 打码（api.ez-captcha.com），接口与 CapMonster 类似：
//
//	POST /createTask     {"clientKey": "...", "task": {...}}
//	POST /getTaskResult  {"clientKey": "...", "taskId": "..."}
//
// Flow 用 reCAPTCHA Enterprise，所以默认任务类型是
// ReCaptchaV3EnterpriseTaskProxyless（普通 v3 会被判 UNUSUAL_ACTIVITY）。
type EZCaptcha struct {
	APIKey  string
	BaseURL string
	SiteKey string
	PageURL string
	TaskTyp string // 可覆盖任务类型
	UA      string
	Proxy   string
	HTTP    *http.Client
}

// NewEZCaptcha 用 key 构造 EZCaptcha 打码器。
func NewEZCaptcha(apiKey string) *EZCaptcha {
	taskType := strings.TrimSpace(os.Getenv("EZCAPTCHA_TYPE"))
	if taskType == "" {
		taskType = "ReCaptchaV3TaskProxyless"
	}
	return &EZCaptcha{
		APIKey:  strings.TrimSpace(apiKey),
		BaseURL: "https://api.ez-captcha.com",
		SiteKey: flowRecaptchaSiteKey,
		PageURL: flowPageURL,
		TaskTyp: taskType,
		HTTP:    &http.Client{Timeout: 120 * time.Second},
	}
}

// Balance 查询余额（USD）。
func (e *EZCaptcha) Balance(ctx context.Context) (float64, error) {
	var out struct {
		ErrorID  int     `json:"errorId"`
		ErrorMsg string  `json:"errorDescription"`
		Balance  float64 `json:"balance"`
	}
	if err := e.post(ctx, "/getBalance", map[string]any{"clientKey": e.APIKey}, &out); err != nil {
		return 0, err
	}
	if out.ErrorID != 0 {
		return 0, fmt.Errorf("ezcaptcha: %s", out.ErrorMsg)
	}
	return out.Balance, nil
}

func (e *EZCaptcha) Solve(ctx context.Context, action string) (string, string, error) {
	if e.APIKey == "" {
		return "", "", errors.New("ezcaptcha: 未配置 api key")
	}
	if action == "" {
		action = "VIDEO_GENERATION"
	}
	taskType := e.TaskTyp
	if taskType == "" {
		taskType = "ReCaptchaV3TaskProxyless"
	}
	task := map[string]any{
		"type":       taskType,
		"websiteURL": e.PageURL,
		"websiteKey": e.SiteKey,
		"pageAction": action,
	}
	if strings.Contains(strings.ToLower(taskType), "enterprise") || os.Getenv("EZCAPTCHA_ENTERPRISE") == "1" {
		task["enterprise"] = true
	}
	if e.Proxy != "" {
		if pt, addr, port, user, pass, ok := parseCaptchaProxy(e.Proxy); ok {
			task["proxyType"] = pt
			task["proxyAddress"] = addr
			task["proxyPort"] = port
			if user != "" {
				task["proxyLogin"] = user
				task["proxyPassword"] = pass
			}
		}
	}
	var created struct {
		ErrorID  int    `json:"errorId"`
		ErrorMsg string `json:"errorDescription"`
		TaskID   string `json:"taskId"`
	}
	if err := e.post(ctx, "/createTask", map[string]any{"clientKey": e.APIKey, "task": task}, &created); err != nil {
		return "", "", fmt.Errorf("ezcaptcha: 建任务失败: %w", err)
	}
	if created.ErrorID != 0 {
		return "", "", fmt.Errorf("ezcaptcha: %s", created.ErrorMsg)
	}
	if created.TaskID == "" {
		return "", "", errors.New("ezcaptcha: 未返回 taskId")
	}

	deadline := time.Now().Add(180 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
		var res struct {
			ErrorID    int    `json:"errorId"`
			ErrorMsg   string `json:"errorDescription"`
			Status     string `json:"status"`
			Solution   struct {
				Token     string `json:"gRecaptchaResponse"`
				UserAgent string `json:"userAgent"`
			} `json:"solution"`
		}
		if err := e.post(ctx, "/getTaskResult", map[string]any{"clientKey": e.APIKey, "taskId": created.TaskID}, &res); err != nil {
			continue
		}
		if res.ErrorID != 0 {
			return "", "", fmt.Errorf("ezcaptcha: %s", res.ErrorMsg)
		}
		if strings.EqualFold(res.Status, "ready") && res.Solution.Token != "" {
			ua := res.Solution.UserAgent
			if e.UA != "" {
				ua = e.UA
			}
			return res.Solution.Token, ua, nil
		}
	}
	return "", "", errors.New("ezcaptcha: 打码超时")
}

func (e *EZCaptcha) post(ctx context.Context, path string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ezcaptcha %s: HTTP %d %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return json.Unmarshal(raw, out)
}
