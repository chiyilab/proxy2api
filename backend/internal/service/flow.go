package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cyi-cc/vivid2api/backend/internal/browserx"
	"github.com/cyi-cc/vivid2api/backend/internal/dto"
	"github.com/cyi-cc/vivid2api/backend/internal/platform"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/aistudio"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/flow"
	"github.com/cyi-cc/vivid2api/backend/internal/store"
)

const (
	settingFlowEngineURL  = "flow_engine_url"
	settingFlowEngineKey  = "flow_engine_key"
	settingFlowCaptchaKey = "flow_captcha_key"
	settingFlowEngineUser = "flow_engine_admin"
	settingFlowEnginePass = "flow_engine_password"

	defaultFlowEngineURL = "http://127.0.0.1:8010"
	defaultFlowEngineKey = "han1234"
)

// FlowSvc 系统设置里的 Flow 渠道配置（引擎地址、密钥、CapMonster key）。
type FlowSvc struct {
	DB *platform.DB
}

func settingValue(ctx context.Context, q *store.Queries, key, envName, def string) string {
	if v, err := q.GetSetting(ctx, key); err == nil && strings.TrimSpace(v.Value) != "" {
		return strings.TrimSpace(v.Value)
	}
	if envName != "" {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			return v
		}
	}
	return def
}

func putSetting(ctx context.Context, q *store.Queries, key, value string) error {
	return q.UpsertSetting(ctx, store.UpsertSettingParams{Key: key, Value: value})
}

// flowConfig 读取当前配置（未设置时给默认值）。
func flowConfig(ctx context.Context, q *store.Queries) (engineURL, engineKey, captchaKey, admin, passwd string) {
	engineURL = settingValue(ctx, q, settingFlowEngineURL, "FLOW_ENGINE_URL", defaultFlowEngineURL)
	engineKey = settingValue(ctx, q, settingFlowEngineKey, "FLOW_ENGINE_KEY", defaultFlowEngineKey)
	captchaKey = settingValue(ctx, q, settingFlowCaptchaKey, "FLOW_CAPMONSTER_KEY", "")
	admin = settingValue(ctx, q, settingFlowEngineUser, "", "admin")
	passwd = settingValue(ctx, q, settingFlowEnginePass, "", "admin")
	return
}

// Config 回显设置页。
func (s *FlowSvc) Config() (dto.FlowConfigView, error) {
	ctx := context.Background()
	url, key, ck, admin, _ := flowConfig(ctx, s.DB.Q)
	view := dto.FlowConfigView{
		EngineURL: url, EngineKey: maskSecret(key), CaptchaKey: maskSecret(ck), EngineAdmin: admin,
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(strings.TrimRight(url, "/") + "/v1/models")
	if err == nil {
		resp.Body.Close()
		view.EngineReachable = resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusUnauthorized
	}
	// 余额随配置一起返回：设置页一打开就有数字，失败也带回原因
	if strings.TrimSpace(ck) == "" {
		view.CaptchaBalanceMsg = "未配置 CapMonster Key"
	} else {
		bctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		bal, berr := flow.NewCapMonster(ck, "").Balance(bctx)
		cancel()
		if berr != nil {
			view.CaptchaBalanceMsg = berr.Error()
		} else {
			view.CaptchaBalance = fmt.Sprintf("%.3f", bal)
		}
	}
	return view, nil
}

// Balance 查询打码服务余额（CapMonster，USD）。
func (s *FlowSvc) Balance() (dto.FlowBalanceView, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _, ck, _, _ := flowConfig(ctx, s.DB.Q)
	if strings.TrimSpace(ck) == "" {
		return dto.FlowBalanceView{OK: false, Msg: "未配置 CapMonster Key"}, nil
	}
	cm := flow.NewCapMonster(ck, "")
	bal, err := cm.Balance(ctx)
	if err != nil {
		return dto.FlowBalanceView{OK: false, Msg: err.Error()}, nil
	}
	return dto.FlowBalanceView{OK: true, Balance: fmt.Sprintf("%.3f", bal)}, nil
}

// SaveConfig 保存设置；同时把 CapMonster key 推给引擎（/api/captcha/config）。
func (s *FlowSvc) SaveConfig(d dto.FlowConfigDto) (dto.FlowConfigView, error) {
	ctx := context.Background()
	if v := strings.TrimSpace(d.EngineUrl); v != "" {
		if err := putSetting(ctx, s.DB.Q, settingFlowEngineURL, v); err != nil {
			return dto.FlowConfigView{}, err
		}
	}
	if v := strings.TrimSpace(d.EngineKey); v != "" && !strings.Contains(v, "*") {
		if err := putSetting(ctx, s.DB.Q, settingFlowEngineKey, v); err != nil {
			return dto.FlowConfigView{}, err
		}
	}
	if v := strings.TrimSpace(d.EngineAdmin); v != "" {
		_ = putSetting(ctx, s.DB.Q, settingFlowEngineUser, v)
	}
	if d.EnginePassword != nil {
		if v := strings.TrimSpace(*d.EnginePassword); v != "" {
			_ = putSetting(ctx, s.DB.Q, settingFlowEnginePass, v)
		}
	}
	if v := strings.TrimSpace(d.CaptchaKey); v != "" && !strings.Contains(v, "*") {
		if err := putSetting(ctx, s.DB.Q, settingFlowCaptchaKey, v); err != nil {
			return dto.FlowConfigView{}, err
		}
	}
	url, key, ck, admin, passwd := flowConfig(ctx, s.DB.Q)
	view := dto.FlowConfigView{EngineURL: url, EngineKey: maskSecret(key), CaptchaKey: maskSecret(ck), EngineAdmin: admin}
	if ck != "" {
		// 更新内存里的 key，并立即推到 CloakBrowser 里的 CapMonster 扩展
		browserx.SetExtKey(ck)
		browserx.PushExtKeyToCloakAsync(ck)
		if err := pushCaptchaConfig(ctx, url, admin, passwd, ck); err == nil {
			view.CaptchaPushed = true
		}
	}
	return view, nil
}

// pushCaptchaConfig 把 CapMonster key 写进 flow2api 的打码配置（立即生效，无需重启）。
func pushCaptchaConfig(ctx context.Context, baseURL, admin, passwd, key string) error {
	base := strings.TrimRight(baseURL, "/")
	hc := &http.Client{Timeout: 15 * time.Second}
	loginBody, _ := json.Marshal(map[string]string{"username": admin, "password": passwd})
	resp, err := hc.Post(base+"/api/admin/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("engine login: HTTP %d", resp.StatusCode)
	}
	var sess struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &sess) != nil || sess.Token == "" {
		return errors.New("engine login: no token")
	}
	payload, _ := json.Marshal(map[string]any{
		"captcha_method":      "capmonster",
		"capmonster_api_key":  key,
		"capmonster_base_url": "https://api.capmonster.cloud",
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/captcha/config", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "admin_session", Value: sess.Token})
	cfgResp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer cfgResp.Body.Close()
	if cfgResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(cfgResp.Body, 1<<20))
		return fmt.Errorf("engine captcha config: HTTP %d %s", cfgResp.StatusCode, truncateStr(string(body), 200))
	}
	return nil
}

// FlowCredits 只读引擎侧该账号的 Flow 积分（不生成，用于导入/巡检刷新额度列）。
// FlowRegister 把账号 cookie 注册进引擎并返回 Flow 积分。
// 导入/探测时调用：额度列在导入完成时就有值，不用等第一次生成。
func FlowRegister(ctx context.Context, q *store.Queries, cookie, email, proxy string) (int, []byte, error) {
	if strings.TrimSpace(os.Getenv("FLOW_DIRECT")) == "1" {
		return flowDirectCredits(ctx, q, cookie)
	}
	engineURL, engineKey, _, admin, passwd := flowConfig(ctx, q)
	engine := flow.NewEngine(engineURL, engineKey, admin, passwd)
	if _, err := engine.EnsureToken(ctx, cookie, email); err != nil {
		return 0, nil, err
	}
	credits, err := engine.Credits(ctx, email)
	return credits, nil, err
}

func FlowCredits(ctx context.Context, q *store.Queries, cookie, email, proxy string) (int, []byte, error) {
	if strings.TrimSpace(os.Getenv("FLOW_DIRECT")) == "1" {
		return flowDirectCredits(ctx, q, cookie)
	}
	engineURL, engineKey, _, admin, passwd := flowConfig(ctx, q)
	engine := flow.NewEngine(engineURL, engineKey, admin, passwd)
	credits, err := engine.Credits(ctx, email)
	return credits, nil, err
}

// flowCookieHeader 把号池凭据换成 Cookie 头:aistudio 存的是 storage-state
// JSON,按目标域导出 Cookie;非 storage 形态(裸 Cookie 串)原样用。
func flowCookieHeader(cred, target string) string {
	var state aistudio.StorageState
	if err := state.UnmarshalJSON([]byte(cred)); err == nil {
		if h, err := state.CookieHeader(target, time.Now()); err == nil && h != "" {
			return h
		}
	}
	return cred
}

// flowDirectCredits 直连查积分:batchexecute rpc=nzlxg,不依赖引擎。
// 顺带返回合并了 Set-Cookie 轮转的凭据（铸造的 OSID 也在里面），
// 调用方写回账号后下次探测免握手。
func flowDirectCredits(ctx context.Context, q *store.Queries, cred string) (int, []byte, error) {
	spec, _ := ResolveUpstreamProxy(ctx, q)
	c, err := flow.NewProtoClient(flowCookieHeader(cred, "https://flow.google.com/"), "", spec)
	if err != nil {
		return 0, nil, err
	}
	credits, err := c.Credits(ctx)
	var state aistudio.StorageState
	if uerr := state.UnmarshalJSON([]byte(cred)); uerr != nil {
		return credits, nil, err
	}
	now := time.Now()
	changed := false
	for _, rc := range c.RotatedCookies() {
		if merr := state.MergeSetCookieHeaders([]string{rc.Header}, rc.URL, now); merr == nil {
			changed = true
		}
	}
	var newCred []byte
	if changed {
		newCred, _ = state.MarshalJSON()
	}
	return credits, newCred, err
}

// FlowVideo 用账号池里的 Google cookie 生成视频，返回 mp4 数据。
// accountID 用于生成后把引擎里的 Flow 积分回写到账号额度列。
func FlowVideo(ctx context.Context, q *store.Queries, accountID int64, cookie, email, model, prompt string, duration int64, ratio string, refs []dto.RefData) ([]byte, string, error) {
	// FLOW_DIRECT=1 走纯 Go 直连（不经过引擎）；否则用引擎。
	if strings.TrimSpace(os.Getenv("FLOW_DIRECT")) == "1" {
		return flowDirectVideo(ctx, q, accountID, cookie, email, model, prompt, duration, ratio)
	}
	engineURL, engineKey, _, admin, passwd := flowConfig(ctx, q)
	engine := flow.NewEngine(engineURL, engineKey, admin, passwd)
	opts := flow.Options{AspectRatio: ratio}
	if duration > 0 {
		opts.Duration = int(duration)
	}
	images := make([]string, 0, len(refs))
	for _, r := range refs {
		if len(r.Data) == 0 {
			continue
		}
		mime := r.MIME
		if mime == "" {
			mime = "image/png"
		}
		images = append(images, "data:"+mime+";base64,"+base64.StdEncoding.EncodeToString(r.Data))
	}
	res, err := engine.GenerateVideo(ctx, flow.VideoRequest{
		Model: model, Options: opts, Prompt: prompt, ImageURLs: images, Cookie: cookie, Email: email,
	})
	if err != nil {
		return nil, "", err
	}
	// 生成成功后刷新 Flow 积分（额度列展示的就是它）
	if credits, cerr := engine.Credits(ctx, email); cerr == nil {
		c := int64(credits)
		_, _ = q.SyncAccountQuota(ctx, store.SyncAccountQuotaParams{ID: accountID, QuotaRemaining: &c, Provider: "aistudio"})
	}
	data, mime, err := downloadFlowVideo(ctx, res.VideoURL)
	if err != nil {
		return nil, "", err
	}
	return data, mime, nil
}

// flowDirectVideo 纯 Go 直连出片：不依赖 flow2api 引擎。
func flowDirectVideo(ctx context.Context, q *store.Queries, accountID int64, cookie, email, model, prompt string, duration int64, ratio string) ([]byte, string, error) {
	_, _, captchaKey, _, _ := flowConfig(ctx, q)
	// 打码服务：EZCaptcha → YesCaptcha → CapMonster，任一有 key 即可用。
	ezKey := settingValue(ctx, q, "flow_ezcaptcha_key", "EZCAPTCHA_KEY", "")
	yesKey := settingValue(ctx, q, "flow_yescaptcha_key", "YESCAPTCHA_KEY", "")
	if captchaKey == "" && yesKey == "" && ezKey == "" {
		return nil, "", errors.New("flow: 未配置打码 key（EZCaptcha / YesCaptcha / CapMonster 任一）")
	}
	// 提交走 upstream_proxy（住宅出口）：数据中心直连会被判 UNUSUAL_ACTIVITY。
	proxy, _ := ResolveUpstreamProxy(ctx, q)
	// 打码：同一条代理交给打码服务，保证 token 与请求同出口 IP。
	var solver flow.CaptchaSolver
	captchaProxy := settingValue(ctx, q, "flow_captcha_proxy", "FLOW_CAPTCHA_PROXY", proxy)
	switch {
	case ezKey != "":
		ez := flow.NewEZCaptcha(ezKey)
		ez.Proxy = captchaProxy
		solver = ez
	case yesKey != "":
		yes := flow.NewYesCaptcha(yesKey)
		yes.Proxy = captchaProxy
		solver = yes
	default:
		solver = flow.NewCapMonster(captchaKey, "")
	}
	aspect := "LANDSCAPE"
	if strings.TrimSpace(ratio) == "9:16" {
		aspect = "PORTRAIT"
	}
	data, mime, err := flow.Generate(ctx, flow.DirectRequest{
		Cookie: flowCookieHeader(cookie, "https://flow.google.com/"),
		Email:  email, Model: model, Prompt: prompt,
		Aspect: aspect, Duration: int(duration), Captcha: solver, Proxy: proxy,
	})
	if err != nil {
		return nil, "", err
	}
	return data, mime, nil
}

func downloadFlowVideo(ctx context.Context, url string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("下载视频失败: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return nil, "", err
	}
	mime := resp.Header.Get("Content-Type")
	if mime == "" {
		mime = "video/mp4"
	}
	return data, mime, nil
}

func maskSecret(v string) string {
	if v == "" {
		return ""
	}
	if len(v) <= 8 {
		return strings.Repeat("*", len(v))
	}
	return v[:4] + strings.Repeat("*", 8) + v[len(v)-4:]
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

var _ = sql.ErrNoRows
