package aistudio

import (
	"context"
	"os"
	"testing"
	"time"
)

// 手动续期验证:AISTUDIO_LIVE=1 AISTUDIO_COOKIE_FILE=F:\_aistudio_cookie.txt go test -run TestZZCookieRenew -v
func TestZZCookieRenew(t *testing.T) {
	if os.Getenv("AISTUDIO_LIVE") != "1" {
		t.Skip()
	}
	cf := os.Getenv("AISTUDIO_COOKIE_FILE")
	if cf == "" {
		cf = `F:\_aistudio_cookie.txt`
	}
	raw, err := os.ReadFile(cf)
	if err != nil {
		t.Fatalf("cookie file: %v", err)
	}
	stateJSON, err := StorageStateFromCookieHeader(string(raw))
	if err != nil {
		t.Fatalf("storage state: %v", err)
	}
	proxy := os.Getenv("AISTUDIO_PROXY")
	if proxy == "" {
		proxy = "socks5://127.0.0.1:7897"
	}

	// 1) 直接探测(不刷新)——看新 cookie 当前状态
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, perr := Probe(ctx, stateJSON, proxy)
	if perr != nil {
		t.Logf("probe(直) ERR: %v", perr)
	} else {
		t.Logf("probe(直) ok tier=%s email=%s models=%d", res.Tier, res.Email, res.ModelCount)
	}

	// 2) 协议续期
	fresh, email, rerr := RefreshCookies(ctx, stateJSON, proxy)
	if rerr != nil {
		t.Fatalf("refresh ERR: %v", rerr)
	}
	t.Logf("refresh ok email=%q freshBytes=%d", email, len(fresh))

	// 3) 刷新后再探测
	res2, perr2 := Probe(ctx, fresh, proxy)
	if perr2 != nil {
		t.Fatalf("probe(刷新后) ERR: %v", perr2)
	}
	t.Logf("probe(刷新后) ok tier=%s email=%s models=%d", res2.Tier, res2.Email, res2.ModelCount)
}

// AISTUDIO_LIVE=1 AISTUDIO_COOKIE_FILE=... go test -run TestZZCookieGenerate -v
// 用真 cookie 走完整 Generate(WAA VM + 提交),验证浏览器能干的事在池子里也行。
func TestZZCookieGenerate(t *testing.T) {
	if os.Getenv("AISTUDIO_LIVE") != "1" {
		t.Skip()
	}
	cf := os.Getenv("AISTUDIO_COOKIE_FILE")
	if cf == "" {
		cf = `F:\_aistudio_cookie2.txt`
	}
	raw, err := os.ReadFile(cf)
	if err != nil {
		t.Fatalf("cookie file: %v", err)
	}
	stateJSON, err := StorageStateFromCookieHeader(string(raw))
	if err != nil {
		t.Fatalf("storage state: %v", err)
	}
	proxy := os.Getenv("AISTUDIO_PROXY")
	if proxy == "" {
		proxy = "socks5://127.0.0.1:7897"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cl := NewClient(func(id int64, cookies []byte) {
		t.Logf("[cookie merged %d bytes]", len(cookies))
	})
	out, err := cl.Generate(ctx, AccountRuntime{
		ID: 1, StorageJSON: stateJSON, Proxy: proxy,
		WorkDir: `F:\_aitest\acct_qq28499`,
	}, "gemini-3.8-flash", "用一句话回复:你好", false, nil, nil)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	t.Logf("text=%q usage=%+v", out.Text, out.Usage)
}
