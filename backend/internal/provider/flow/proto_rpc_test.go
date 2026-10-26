package flow

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProtoRPC(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	project := os.Getenv("FLOW_PROJECT")
	info, err := c.Bootstrap(ctx, project)
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	t.Logf("bl=%s sid=%s at=%d", info.Bootloader, info.Session, len(info.AT))

	cm := NewCapMonster(os.Getenv("CAPMONSTER_KEY"), "")
	cm.PageURL = "https://flow.google.com/project/" + project
	cm.Proxy = os.Getenv("FLOW_CAPTCHA_PROXY")
	token, ua, err := cm.Solve(ctx, "VIDEO_GENERATION")
	if err != nil {
		t.Fatalf("captcha: %v", err)
	}
	t.Logf("captcha ok token=%d ua=%s", len(token), ua)

	c.SetUserAgent(ua)
	arg := BuildVideoTextArgument(project, "a red apple rotating on a wooden table", "veo_3_1_t2v_fast", "LANDSCAPE", token, "SESSION-1")
	srcPath := "/projects"
	if project != "" {
		srcPath = "/project/" + project
	}
	resp, err := c.CallRPC(ctx, info, srcPath, "YhhmEf", arg)
	if err != nil {
		if len(resp) > 600 {
			resp = resp[:600]
		}
		t.Fatalf("rpc: %v body=%s", err, resp)
	}
	if len(resp) > 600 {
		resp = resp[:600]
	}
	t.Logf("rpc resp=%s", resp)
}
