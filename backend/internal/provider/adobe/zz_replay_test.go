package adobe

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
)

// 用真实 ARP+nonce 提交并轮询下载，确认真的出图。
func TestReplayImage(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	arpB, _ := os.ReadFile(`F:\vivid2api\_real_arp.txt`)
	tokB, _ := os.ReadFile(`F:\_tok.txt`)
	arp := strings.TrimSpace(string(arpB))
	token := strings.TrimSpace(string(tokB))
	nonce := strings.TrimSpace(os.Getenv("REAL_NONCE"))
	if arp == "" || token == "" || nonce == "" {
		t.Skip("need arp/token/nonce")
	}
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	sess, err := c.newTLSClient()
	if err != nil {
		t.Fatal(err)
	}
	payload := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a red apple on a wooden table", "1:1", "1K", nil)[0]
	body, _ := json.Marshal(payload)
	req, _ := fhttp.NewRequest(fhttp.MethodPost, submitURL, bytes.NewReader(body))
	req.Header = fhttp.Header{
		"authorization":      {"Bearer " + token},
		"x-api-key":          {"clio-playground-web"},
		"x-arp-session-id":   {arp},
		"x-nonce":            {nonce},
		"content-type":       {"application/json"},
		"accept":             {"*/*"},
		"accept-language":    {"en-US,en;q=0.9"},
		"origin":             {"https://firefly.adobe.com"},
		"priority":           {"u=1, i"},
		"referer":            {"https://firefly.adobe.com/"},
		"sec-fetch-dest":     {"empty"},
		"sec-fetch-mode":     {"cors"},
		"sec-fetch-site":     {"cross-site"},
		"user-agent":         {sess.fp.userAgent},
		fhttp.HeaderOrderKey: {"accept", "accept-language", "authorization", "content-type", "origin", "priority", "referer", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "user-agent", "x-api-key", "x-arp-session-id", "x-nonce"},
	}
	if sess.fp.secCHUA != "" {
		req.Header.Set("sec-ch-ua", sess.fp.secCHUA)
		req.Header.Set("sec-ch-ua-mobile", "?0")
		req.Header.Set("sec-ch-ua-platform", sess.fp.platform)
	}
	resp, err := sess.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("submit %d %s", resp.StatusCode, clip(raw, 300))
	if resp.StatusCode != 200 {
		t.Fatal("submit failed")
	}
	var j struct {
		Links struct {
			Result struct{ Href string } `json:"result"`
		} `json:"links"`
	}
	_ = json.Unmarshal(raw, &j)
	href := j.Links.Result.Href
	if href == "" {
		t.Fatal("no result link")
	}
	// 轮询结果
	for i := 0; i < 40; i++ {
		time.Sleep(3 * time.Second)
		r2, _ := fhttp.NewRequest(fhttp.MethodGet, href, nil)
		r2.Header = fhttp.Header{"authorization": {"Bearer " + token}, "x-api-key": {"clio-playground-web"}, "accept": {"*/*"}}
		res, e := sess.client.Do(r2)
		if e != nil {
			continue
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		if u, _ := m["url"].(string); u != "" {
			img, _ := fhttp.NewRequest(fhttp.MethodGet, u, nil)
			ir, e2 := sess.client.Do(img)
			if e2 == nil {
				data, _ := io.ReadAll(ir.Body)
				ir.Body.Close()
				_ = os.WriteFile(`F:\vivid2api\_replay_img.png`, data, 0o644)
				t.Logf("SAVED %d bytes", len(data))
				return
			}
		}
		t.Logf("poll %d: %s", i, clip(b, 160))
	}
}
