package sentinel

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// sdkPathForTest 取一份本地 sdk.js 用于离线门禁：
// 1) env OPENAI_SENTINEL_SDK_FILE 2) 仓库内 gojsvm/_upstream/sdk.js 3) 临时缓存。
// 都没有时返回 ""（测试跳过）。
func sdkPathForTest(t *testing.T) string {
	t.Helper()
	candidates := []string{
		os.Getenv("OPENAI_SENTINEL_SDK_FILE"),
		filepath.Join("..", "..", "..", "gojsvm", "_upstream", "sdk.js"),
	}
	wd, _ := os.Getwd()
	abs := filepath.Join(wd, "..", "..", "..", "gojsvm", "_upstream", "sdk.js")
	candidates = append(candidates, abs)
	for _, c := range candidates {
		if c == "" {
			continue
		}
		st, err := os.Stat(c)
		if err == nil && st.Size() > 0 {
			return c
		}
	}
	return ""
}

func TestRequirementsOffline(t *testing.T) {
	sdk := sdkPathForTest(t)
	if sdk == "" {
		t.Skip("未找到本地 sdk.js（设 OPENAI_SENTINEL_SDK_FILE）")
	}
	payload := map[string]any{
		"action":       "requirements",
		"flow":         "authorize_continue",
		"device_id":    "11111111-2222-4333-8444-555555555555",
		"user_agent":   "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36",
		"screen_width": 1920, "screen_height": 1080,
		"language": "en-US", "languages": []string{"en-US", "en"},
		"platform": "Win32", "vendor": "Google Inc.",
		"hardware_concurrency": 8, "device_memory": 8,
		"max_touch_points": 0, "device_pixel_ratio": 1,
		"timezone": "Asia/Taipei",
	}
	sb, err := NewSandbox(sdk, payload, t.Logf)
	if err != nil {
		t.Fatalf("沙箱创建失败: %v", err)
	}
	defer sb.Close()
	out, err := sb.Run(context.Background(), payload, 25*time.Second)
	if err != nil {
		t.Fatalf("requirements 执行失败: %v", err)
	}
	if msg := toStr(out["error"]); msg != "" {
		t.Fatalf("requirements 返回 error: %s", msg)
	}
	requestP := toStr(out["request_p"])
	if requestP == "" {
		t.Fatal("requirements 未返回 request_p")
	}
	t.Logf("request_p 前 40 字符: %.40s (len=%d)", requestP, len(requestP))
}

// TestSDKLoadsOnly 只验证 sdk.js 能被沙箱语法加载 + SentinelSDK 暴露（快速门禁）。
func TestSDKLoadsOnly(t *testing.T) {
	sdk := sdkPathForTest(t)
	if sdk == "" {
		t.Skip("未找到本地 sdk.js（设 OPENAI_SENTINEL_SDK_FILE）")
	}
	payload := map[string]any{"action": "requirements", "flow": "authorize_continue",
		"device_id":  "11111111-2222-4333-8444-555555555555",
		"user_agent": "Mozilla/5.0", "platform": "Win32", "vendor": "Google Inc.",
		"screen_width": 1920, "screen_height": 1080, "language": "en-US",
		"languages": []string{"en-US"}, "hardware_concurrency": 8,
		"device_pixel_ratio": 1, "timezone": "UTC"}
	sb, err := NewSandbox(sdk, payload, t.Logf)
	if err != nil {
		t.Fatalf("沙箱创建失败: %v", err)
	}
	defer sb.Close()
	out, err := sb.Run(context.Background(), payload, 10*time.Second)
	if err != nil {
		t.Fatalf("sdk 加载/执行失败: %v", err)
	}
	_ = out
	t.Log("sdk.js 加载并执行 requirements 无崩溃")

	// 同一沙箱再跑一次 requirements：验证常驻 VM 复用
	out2, err := sb.Run(context.Background(), payload, 10*time.Second)
	if err != nil {
		t.Fatalf("复用沙箱第二次 Run 失败: %v", err)
	}
	_ = out2
	t.Log("沙箱复用第二次 action 无崩溃")
}
