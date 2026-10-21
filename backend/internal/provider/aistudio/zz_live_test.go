package aistudio

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func liveState(t *testing.T) []byte {
	raw, err := os.ReadFile("/tmp/a2a_state/state.json")
	if err != nil {
		t.Skip("no state file")
	}
	return raw
}

func TestZZProbe(t *testing.T) {
	if os.Getenv("AISTUDIO_LIVE") != "1" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := Probe(ctx, liveState(t), "socks5://127.0.0.1:7897")
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	t.Logf("tier=%s models=%d", res.Tier, res.ModelCount)
}

func TestZZText(t *testing.T) {
	if os.Getenv("AISTUDIO_LIVE") != "1" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cl := NewClient(func(id int64, cookies []byte) {
		var arr []json.RawMessage
		_ = json.Unmarshal(cookies, &arr)
		t.Logf("cookies updated: %d", len(arr))
	})
	out, err := cl.Generate(ctx, AccountRuntime{
		ID: 1, StorageJSON: liveState(t), Proxy: "socks5://127.0.0.1:7897",
		WorkDir: "/tmp/aitest/acct1",
	}, "gemini-3.8-flash", "用一句话说你好", false, nil, nil)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	t.Logf("text=%q usage=%+v", out.Text, out.Usage)
}

func TestZZUpload(t *testing.T) {
	if os.Getenv("AISTUDIO_LIVE") != "1" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cl := NewClient(nil)
	pool := cl.poolFor(AccountRuntime{
		ID: 1, StorageJSON: liveState(t), Proxy: "socks5://127.0.0.1:7897",
		WorkDir: "/tmp/aitest/acct1",
	})
	worker, release, err := pool.Acquire(ctx, "gemini-3.8-flash")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ref, _ := os.ReadFile("/tmp/cat2.jpg")
	files, token, uploaded, err := cl.uploadRefFiles(ctx, worker, "socks5://127.0.0.1:7897", []Blob{{MIME: "image/jpeg", Data: ref}})
	t.Logf("files=%+v token=%d uploaded=%v err=%v", files, len(token), uploaded, err)
}

func TestZZImageRef(t *testing.T) {
	if os.Getenv("AISTUDIO_LIVE") != "1" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cl := NewClient(nil)
	ref, _ := os.ReadFile("/tmp/cat2.jpg")
	out, err := cl.Generate(ctx, AccountRuntime{
		ID: 1, StorageJSON: liveState(t), Proxy: "socks5://127.0.0.1:7897",
		WorkDir: "/tmp/aitest/acct1",
	}, "gemini-nano-banana-2.1", "把图里的猫画成像素风", true,
		[]Blob{{MIME: "image/jpeg", Data: ref}}, &ImageConfig{ImageSize: "2K"})
	if err != nil {
		t.Fatalf("generate image ref: %v", err)
	}
	t.Logf("text=%q media=%d", out.Text, len(out.Media))
	for i, m := range out.Media {
		os.WriteFile("/tmp/ref-img"+string(rune('a'+i))+".jpg", m.Data, 0644)
		t.Logf("media[%d] mime=%s bytes=%d", i, m.MIME, len(m.Data))
	}
}

func TestZZImage(t *testing.T) {
	if os.Getenv("AISTUDIO_LIVE") != "1" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cl := NewClient(nil)
	out, err := cl.Generate(ctx, AccountRuntime{
		ID: 1, StorageJSON: liveState(t), Proxy: "socks5://127.0.0.1:7897",
		WorkDir: "/tmp/aitest/acct1",
	}, "gemini-nano-banana-2.1", "一只在草地上奔跑的橘猫，摄影风格", true, nil, &ImageConfig{ImageSize: "2K"})
	if err != nil {
		t.Fatalf("generate image: %v", err)
	}
	t.Logf("text=%q media=%d", out.Text, len(out.Media))
	for i, m := range out.Media {
		t.Logf("media[%d] mime=%s bytes=%d name=%s", i, m.MIME, len(m.Data), m.Name)
	}
}
