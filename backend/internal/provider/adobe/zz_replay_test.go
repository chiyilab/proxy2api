package adobe

// 临时:用浏览器成功请求里的 arp+nonce+token 从 Go 原样重放,判定 Go 请求层是否可用。
// 不提交此文件。

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
)

func TestReplayGood(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	tok, err1 := os.ReadFile(`F:\_tok.txt`)
	arp, err2 := os.ReadFile(`F:\_good_arp.txt`)
	nonce, err3 := os.ReadFile(`F:\_good_nonce.txt`)
	if err1 != nil || err2 != nil || err3 != nil {
		t.Skip("missing replay inputs")
	}
	token, arpS, nonceS := strings.TrimSpace(string(tok)), strings.TrimSpace(string(arp)), strings.TrimSpace(string(nonce))
	_, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := NewClient("", os.Getenv("ADOBE_TEST_PROXY"))
	sess, err := c.newTLSClient()
	if err != nil {
		t.Fatal(err)
	}
	payload := BuildImagePayloadCandidates("gpt-image-2.5-flare", "a red apple", "1:1", "1K", nil)[0]
	body, _ := json.Marshal(payload)
	do := func(name string, hdr fhttp.Header) {
		req, _ := fhttp.NewRequest(fhttp.MethodPost, submitURL, bytes.NewReader(body))
		req.Header = hdr
		resp, err := sess.client.Do(req)
		if err != nil {
			t.Logf("%s: err=%v", name, err)
			return
		}
		bd, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Logf("%s: %d status=%s consume=%s %.140s", name, resp.StatusCode, resp.Header.Get("x-task-status"), resp.Header.Get("x-access-consumption-status"), bd)
	}
	base := func() fhttp.Header {
		return fhttp.Header{
			"accept":             {"*/*"},
			"accept-language":    {"zh-CN,zh;q=0.9,en;q=0.8,en-GB;q=0.7,en-US;q=0.6"},
			"authorization":      {"Bearer " + token},
			"content-type":       {"application/json"},
			"origin":             {"https://firefly.adobe.com"},
			"referer":            {"https://firefly.adobe.com/"},
			"sec-ch-ua":          {sess.fp.secCHUA},
			"sec-ch-ua-mobile":   {"?0"},
			"sec-ch-ua-platform": {sess.fp.platform},
			"sec-fetch-dest":     {"empty"},
			"sec-fetch-mode":     {"cors"},
			"sec-fetch-site":     {"cross-site"},
			"user-agent":         {sess.fp.userAgent},
			"x-api-key":          {"clio-playground-web"},
			fhttp.HeaderOrderKey: {"accept", "accept-language", "authorization", "content-type", "origin", "priority", "referer", "sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "user-agent", "x-api-key", "x-arp-session-id", "x-nonce"},
		}
	}
	h := base()
	h["x-arp-session-id"] = []string{arpS}
	h["x-nonce"] = []string{nonceS}
	h["priority"] = []string{"u=1, i"}
	do("good-arp+browser-nonce", h)

	h2 := base()
	h2["x-arp-session-id"] = []string{arpS}
	h2["priority"] = []string{"u=1, i"}
	do("good-arp-no-nonce", h2)

	h3 := base()
	h3["priority"] = []string{"u=1, i"}
	do("no-arp", h3)
}
