package flow

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProtoSession(t *testing.T) {
	if os.Getenv("FLOW_LIVE") != "1" {
		t.Skip("set FLOW_LIVE=1")
	}
	raw, err := os.ReadFile(os.Getenv("FLOW_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie")
	}
	c, err := NewProtoClient(strings.TrimSpace(string(raw)), os.Getenv("FLOW_EMAIL"), os.Getenv("ADOBE_TEST_PROXY"))
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	st, body, err := c.CheckSession(ctx)
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	snippet := body
	if len(snippet) > 200 {
		snippet = snippet[:200]
	}
	t.Logf("projects status=%d body=%s", st, snippet)

	// 用假 recaptcha token 探提交端点：能返回 recaptcha 相关错误说明报文/端点对了
	body2 := BuildVideoBody("00000000-0000-4000-8000-000000000000", "a red apple", "veo_3_1_t2v_fast", "VIDEO_ASPECT_RATIO_LANDSCAPE", "dummy", "SESSION-1", NewBatchID())
	st2, resp2, err := c.SubmitVideoText(ctx, body2)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if len(resp2) > 300 {
		resp2 = resp2[:300]
	}
	t.Logf("submit status=%d body=%s", st2, resp2)
}
