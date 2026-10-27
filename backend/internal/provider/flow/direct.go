package flow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 直连出片入口：一次调用 = 建项目（可选）→ 打码 → 提交 → 轮询 → 下载。
// 不经过 flow2api 引擎，也不强制代理（proxy 为空即直连）。
type DirectRequest struct {
	Cookie    string
	Email     string
	Proxy     string // 留空 = 直连
	Model     string // veo-3.1-fast / veo-omni-flash
	Prompt    string
	Aspect    string // LANDSCAPE / PORTRAIT
	Duration  int
	ProjectID string // 已有项目可直接传；为空则新建
	Captcha   CaptchaSolver
	HasImages bool // 参考图模式（调用方需先把图上传成 media，暂未实现）
}

// Generate 直连生成视频，返回 mp4 字节与 mime。
func Generate(ctx context.Context, req DirectRequest) ([]byte, string, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, "", errors.New("flow: 提示词为空")
	}
	if req.HasImages {
		return nil, "", errors.New("flow: 参考图直连尚未实现（需要先上传 media）")
	}
	c, err := NewProtoClient(req.Cookie, req.Email, req.Proxy)
	if err != nil {
		return nil, "", err
	}
	projectID := strings.TrimSpace(req.ProjectID)
	if projectID == "" {
		projectID, err = c.CreateProject(ctx, "vivid2api")
		if err != nil {
			return nil, "", err
		}
	}
	// 项目 id 必须落盘：出问题时可以用它单独回查/续轮询，不必重新提交
	if os.Getenv("FLOW_POLL_DEBUG") == "1" {
		dir := os.Getenv("FLOW_POLL_DEBUG_DIR")
		if dir == "" {
			dir = os.TempDir()
		}
		_ = os.WriteFile(filepath.Join(dir, "_project.txt"), []byte(projectID), 0o644)
	}
	fmt.Printf("project=%s\n", projectID)
	modelKey, err := flowModelKey(req.Model, req.Duration)
	if err != nil {
		return nil, "", err
	}
	aspect := "LANDSCAPE"
	if strings.EqualFold(req.Aspect, "PORTRAIT") || req.Aspect == "9:16" {
		aspect = "PORTRAIT"
	}
	captcha := req.Captcha
	if captcha == nil {
		return nil, "", errors.New("flow: 缺少打码器")
	}
	if ps, ok := captcha.(interface{ SetPageURL(string) }); ok {
		ps.SetPageURL("https://flow.google.com/project/" + projectID)
	}
	token, ua, err := captcha.Solve(ctx, "VIDEO_GENERATION")
	if err != nil {
		return nil, "", err
	}
	c.SetUserAgent(ua)

	// 上游 session_id 格式为 ";{毫秒时间戳}"，错格式会被 RPC 以 code=[3] 拒绝
	sessionID := fmt.Sprintf(";%d", time.Now().UnixMilli())
	ids, err := submitWithBackoff(ctx, c, projectID, req.Prompt, modelKey, aspect, token, sessionID)
	if err != nil {
		return nil, "", err
	}
	videoURL, err := c.PollVideo(ctx, projectID, ids)
	if err != nil {
		return nil, "", err
	}
	return downloadVideo(ctx, videoURL)
}

// flowModelKey 把对外模型名映射成 Flow 的 videoModelKey。
func flowModelKey(model string, duration int) (string, error) {
	switch strings.TrimSpace(model) {
	case ModelVeoFast:
		return "veo_3_1_t2v_fast", nil
	case ModelOmni:
		// omni 走 abra 系列，时长由模型名后缀决定，这里先用 8s 基础名
		if duration == 10 {
			return "abra_t2v_10s", nil
		}
		return "abra_t2v_8s", nil
	}
	return "", fmt.Errorf("flow: 不支持的模型 %q", model)
}

func downloadVideo(ctx context.Context, url string) ([]byte, string, error) {
	// 双引号转义后的签名 URL 可能残留反斜杠（\= \&），URL 本身不含合法反斜杠
	url = strings.ReplaceAll(url, `\`, "")
	// 调试：把最终 URL 落盘，便于比对签名参数
	if os.Getenv("FLOW_POLL_DEBUG") == "1" {
		dir := os.Getenv("FLOW_POLL_DEBUG_DIR")
		if dir == "" {
			dir = os.TempDir()
		}
		_ = os.WriteFile(filepath.Join(dir, "_url.txt"), []byte(url), 0o644)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", flowUserAgent)
	req.Header.Set("Referer", flowAPIBase+"/")
	req.Header.Set("Accept", "*/*")
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("flow: 下载视频失败 HTTP %d", resp.StatusCode)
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
