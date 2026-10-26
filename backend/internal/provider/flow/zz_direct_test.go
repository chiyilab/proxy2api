package flow

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestDirectGenerate 本地跑完整直连链路：建项目 → 打码 → 提交 → 轮询 → 下载。
// 环境变量：
//
//	FLOW_LIVE=1 FLOW_COOKIE_FILE=... FLOW_PROXY=http://127.0.0.1:7897
//	YESCAPTCHA_KEY=...（优先） 或 CAPMONSTER_KEY=...
func TestDirectGenerate(t *testing.T) {
	if os.Getenv("FLOW_LIVE") != "1" {
		t.Skip("set FLOW_LIVE=1")
	}
	raw, err := os.ReadFile(os.Getenv("FLOW_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	var solver CaptchaSolver
	if key := os.Getenv("YESCAPTCHA_KEY"); key != "" {
		yes := NewYesCaptcha(key)
		yes.Proxy = os.Getenv("FLOW_CAPTCHA_PROXY") // 统一出口：与请求用同一条代理
		solver = yes
		t.Logf("solver=yescaptcha proxy=%v", yes.Proxy != "")
	} else {
		solver = NewCapMonster(os.Getenv("CAPMONSTER_KEY"), "")
		t.Logf("solver=capmonster")
	}

	data, mime, err := Generate(ctx, DirectRequest{
		Cookie:   strings.TrimSpace(string(raw)),
		Email:    os.Getenv("FLOW_EMAIL"),
		Proxy:    os.Getenv("FLOW_PROXY"),
		Model:    ModelVeoFast,
		Prompt:   "a red apple rotating slowly on a wooden table, studio lighting",
		Aspect:   "LANDSCAPE",
		Duration: 8,
		Captcha:  solver,
	})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	t.Logf("ok bytes=%d mime=%s", len(data), mime)
	out := os.Getenv("FLOW_OUT")
	if out == "" {
		out = "F:/_direct.mp4"
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Logf("saved %s", out)
}
