package adobe

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
)

// TestLiveArpSubmit:用现成 arp 文件提交,隔离 arp 内容与账号因素。
func TestLiveArpSubmit(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	tokRaw, err := os.ReadFile(`F:\_tok.txt`)
	if err != nil {
		t.Skip("no tok")
	}
	arpRaw, err := os.ReadFile(`F:\_page_arp.txt`)
	if err != nil {
		t.Skip("no arp file")
	}
	token := strings.TrimSpace(string(tokRaw))
	arp := strings.TrimSpace(string(arpRaw))
	t.Logf("submit arp len=%d", len(arp))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	proxy := os.Getenv("ADOBE_TEST_PROXY")
	src, err := NewPool("").sherlockSource()
	if err != nil {
		t.Fatalf("src: %v", err)
	}
	_, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
		SherlockJS: src, SeedCookies: os.Getenv("ADOBE_TEST_SEED"), PageURL: "https://firefly.adobe.com/",
		ClientID: clioClientID, UserAgent: sherlockUA, Proxy: proxy,
		Log: func(m string) {},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sess.Close()
	models := strings.Fields(os.Getenv("ADOBE_TEST_MODELS"))
	if len(models) == 0 {
		models = []string{"gpt-image-2.5-flare"}
	}
	var submitCookies string
	if cf := os.Getenv("ADOBE_TEST_SUBCOOKIE"); cf != "" {
		if b, err := os.ReadFile(cf); err == nil {
			submitCookies = strings.TrimSpace(string(b))
		}
	}
	for att, model := range models {
		payloads := BuildImagePayloadCandidates(model, "a red apple", "1:1", "1K", nil)
		body, _ := json.Marshal(payloads[0])
		code, resp, serr := sess.SubmitSameClient(ctx, token, arp, submitCookies, buildSubmitNonce(token, "a red apple"), body)
		t.Logf("attempt %d(%s): %d %s err=%v", att, model, code, clip([]byte(resp), 200), serr)
		if code == 200 {
			return
		}
		time.Sleep(8 * time.Second)
	}
}
