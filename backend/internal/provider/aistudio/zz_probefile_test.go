package aistudio

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestZZProbeFile(t *testing.T) {
	path := os.Getenv("AISTUDIO_COOKIE_FILE")
	if path == "" {
		t.Skip("no file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skip("read")
	}
	state, err := StorageStateFromCookieHeader(string(raw))
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, err := Probe(ctx, state, os.Getenv("ADOBE_TEST_PROXY"))
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	t.Logf("email=%q tier=%v models=%d", res.Email, res.Tier, res.ModelCount)
}
