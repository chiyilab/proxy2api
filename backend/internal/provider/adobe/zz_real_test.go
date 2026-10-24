package adobe

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
)

// 新鲜真实 ARP：先用真实 nonce 和本地 nonce 各试一次，确认 200 后再做差分。
func TestRealARP(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	arpB, err := os.ReadFile(`F:\vivid2api\_real_arp.txt`)
	if err != nil {
		t.Skip("no arp")
	}
	tokB, err := os.ReadFile(`F:\_tok.txt`)
	if err != nil {
		t.Skip("no tok")
	}
	arp := strings.TrimSpace(string(arpB))
	token := strings.TrimSpace(string(tokB))
	realNonce := strings.TrimSpace(os.Getenv("REAL_NONCE"))
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	sess, err := c.newTLSClient()
	if err != nil {
		t.Fatal(err)
	}
	post := func(name, nonce, prompt string) int {
		payload := BuildImagePayloadCandidates("gpt-image-2.5-flare", prompt, "1:1", "1K", nil)[0]
		body, _ := json.Marshal(payload)
		req, _ := fhttp.NewRequest(fhttp.MethodPost, submitURL, bytes.NewReader(body))
		req.Header = fhttp.Header{
			"authorization":      {"Bearer " + token},
			"x-api-key":          {"clio-playground-web"},
			"x-arp-session-id":   {arp},
			"x-nonce":            {nonce},
			"content-type":       {"application/json"},
			"accept":             {"*/*"},
			"accept-language":    {"zh-CN,zh;q=0.9,en;q=0.8,en-GB;q=0.7,en-US;q=0.6"},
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
		resp, derr := sess.client.Do(req)
		if derr != nil {
			t.Logf("%-24s ERR %v", name, derr)
			return 0
		}
		bd, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Logf("%-24s %d %.120s", name, resp.StatusCode, bd)
		return resp.StatusCode
	}
	if realNonce != "" {
		post("real nonce + a red apple", realNonce, "a red apple")
		post("real nonce + cat", realNonce, "猫猫世界第一可爱")
	}
	post("calc nonce + a red apple", buildSubmitNonce(token, "a red apple"), "a red apple")
	post("calc nonce + cat", buildSubmitNonce(token, "猫猫世界第一可爱"), "猫猫世界第一可爱")
}
