package flow

import (
	"context"
	"os"
	"testing"
	"time"
)

// 需要本机 flow2api 引擎在跑：go test ./internal/provider/flow -run TestEngineVideo -v
func TestEngineVideo(t *testing.T) {
	if os.Getenv("FLOW_LIVE") != "1" {
		t.Skip("set FLOW_LIVE=1")
	}
	raw, err := os.ReadFile(os.Getenv("FLOW_COOKIE_FILE"))
	if err != nil {
		t.Skip("no cookie file")
	}
	e := NewEngine(os.Getenv("FLOW_ENGINE"), os.Getenv("FLOW_ENGINE_KEY"), "admin", "admin")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	res, err := e.GenerateVideo(ctx, VideoRequest{
		Model:   ModelVeoFast,
		Options: Options{Duration: 8, AspectRatio: "16:9"},
		Prompt:  "a red apple rotating on a wooden table, cinematic lighting",
		Cookie:  string(raw),
		Email:   os.Getenv("FLOW_EMAIL"),
	})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	t.Logf("video=%s", res.VideoURL)
}
