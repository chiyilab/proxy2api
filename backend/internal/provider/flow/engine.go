package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Engine 是 flow2api 进程的 HTTP 客户端。vivid2api 持有账号池（Google cookie），
// 每次生成前把该账号的 cookie 同步到引擎（幂等），再调 /v1/chat/completions。
type Engine struct {
	BaseURL  string // http://127.0.0.1:8010
	APIKey   string // flow2api 的 api_key
	Admin    string // 管理员账号
	Password string // 管理员密码
	HTTP     *http.Client
}

// NewEngine 从系统设置构造。
func NewEngine(baseURL, apiKey, admin, password string) *Engine {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "http://127.0.0.1:8010"
	}
	if strings.TrimSpace(apiKey) == "" {
		apiKey = "han1234"
	}
	return &Engine{
		BaseURL:  strings.TrimRight(baseURL, "/"),
		APIKey:   apiKey,
		Admin:    firstNonEmpty(admin, "admin"),
		Password: firstNonEmpty(password, "admin"),
		HTTP:     &http.Client{Timeout: 15 * time.Minute},
	}
}

var videoSrcRE = regexp.MustCompile(`<video[^>]*src=['"]([^'"]+)['"]`)

// VideoRequest 一次视频生成请求。
type VideoRequest struct {
	Model     string   // 对外模型名：veo-3.1-fast / veo-omni-flash
	Options   Options  // 时长、方向、参考图张数
	Prompt    string   // 提示词
	ImageURLs []string // 参考图（最多 3 张，支持 data URI 或公网 URL）
	Cookie    string   // 该账号的 Google cookie（账号池真源）
	Email     string   // 账号邮箱，用于引擎侧去重
}

// VideoResult 生成结果。
type VideoResult struct {
	VideoURL string
	Model    string
	Raw      string
}

// GenerateVideo 调引擎生成视频，返回视频直链。
func (e *Engine) GenerateVideo(ctx context.Context, req VideoRequest) (*VideoResult, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, errors.New("flow: 提示词为空")
	}
	resolved, err := ResolveModel(req.Model, Options{
		Duration:      req.Options.Duration,
		AspectRatio:   req.Options.AspectRatio,
		ReferenceImgs: len(req.ImageURLs),
	})
	if err != nil {
		return nil, err
	}
	if _, err := e.EnsureToken(ctx, req.Cookie, req.Email); err != nil {
		return nil, err
	}
	content := []map[string]any{{"type": "text", "text": req.Prompt}}
	for i, u := range req.ImageURLs {
		if i >= MaxReferenceImages {
			break
		}
		content = append(content, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": u},
		})
	}
	body := map[string]any{
		"model":    resolved,
		"messages": []map[string]any{{"role": "user", "content": content}},
	}
	raw, err := e.postV1(ctx, "/v1/chat/completions", body)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("flow: 解析引擎响应失败: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, errors.New(parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return nil, errors.New("flow: 引擎未返回内容")
	}
	text := parsed.Choices[0].Message.Content
	m := videoSrcRE.FindStringSubmatch(text)
	if len(m) < 2 {
		return nil, fmt.Errorf("flow: 响应里没有视频地址: %s", truncate(text, 200))
	}
	return &VideoResult{VideoURL: m[1], Model: req.Model, Raw: text}, nil
}

// ensureToken 保证引擎侧存在该 cookie 对应的 token（已存在则跳过）。
func (e *Engine) EnsureToken(ctx context.Context, cookie, email string) (int64, error) {
	if strings.TrimSpace(cookie) == "" {
		return 0, errors.New("flow: 账号 cookie 为空")
	}
	session, err := e.adminLogin(ctx)
	if err != nil {
		return 0, err
	}
	listURL := e.BaseURL + "/api/tokens"
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	req.AddCookie(&http.Cookie{Name: "admin_session", Value: session})
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var tokens []map[string]any
	_ = json.Unmarshal(raw, &tokens)
	for _, t := range tokens {
		if strings.EqualFold(fmt.Sprint(t["email"]), email) && email != "" {
			if id, ok := t["id"].(float64); ok {
				return int64(id), nil
			}
		}
	}
	add := map[string]any{
		"st":                       "",
		"google_cookies":           cookie,
		"login_account":            email,
		"protocol_mode":            "protocol",
		"auto_refresh_enabled":     true,
		"refresh_interval_minutes": 30,
		"image_enabled":            true,
		"video_enabled":            true,
	}
	body, _ := json.Marshal(add)
	addReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, listURL, bytes.NewReader(body))
	addReq.Header.Set("Content-Type", "application/json")
	addReq.AddCookie(&http.Cookie{Name: "admin_session", Value: session})
	addResp, err := e.HTTP.Do(addReq)
	if err != nil {
		return 0, err
	}
	defer addResp.Body.Close()
	addRaw, _ := io.ReadAll(io.LimitReader(addResp.Body, 1<<20))
	if addResp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("flow: 注册引擎 token 失败: HTTP %d %s", addResp.StatusCode, truncate(string(addRaw), 200))
	}
	var created struct {
		Token struct {
			ID int64 `json:"id"`
		} `json:"token"`
	}
	_ = json.Unmarshal(addRaw, &created)
	return created.Token.ID, nil
}

// Credits 读取引擎侧该账号的 Flow 积分（VideoFX credits），用于额度列展示。
func (e *Engine) Credits(ctx context.Context, email string) (int, error) {
	if strings.TrimSpace(email) == "" {
		return 0, errors.New("flow: email 为空")
	}
	session, err := e.adminLogin(ctx)
	if err != nil {
		return 0, err
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.BaseURL+"/api/tokens", nil)
	req.AddCookie(&http.Cookie{Name: "admin_session", Value: session})
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var tokens []map[string]any
	if err := json.Unmarshal(raw, &tokens); err != nil {
		return 0, err
	}
	for _, t := range tokens {
		if strings.EqualFold(fmt.Sprint(t["email"]), email) {
			if c, ok := t["credits"].(float64); ok {
				return int(c), nil
			}
		}
	}
	return 0, errors.New("flow: 引擎侧没有该账号")
}

func (e *Engine) adminLogin(ctx context.Context) (string, error) {
	body, _ := json.Marshal(map[string]string{"username": e.Admin, "password": e.Password})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, e.BaseURL+"/api/admin/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("flow: 引擎管理员登录失败: HTTP %d %s", resp.StatusCode, truncate(string(raw), 160))
	}
	var parsed struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Token == "" {
		return "", errors.New("flow: 引擎管理员登录未返回 token")
	}
	return parsed.Token, nil
}

func (e *Engine) postV1(ctx context.Context, path string, payload any) ([]byte, error) {
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, e.BaseURL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.APIKey)
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("flow: 引擎返回 HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	return raw, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

var _ = time.Second
