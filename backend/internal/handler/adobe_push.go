package handler

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/vivid2api/backend/internal/provider/adobe"
)

// AdobeARPPush 接收真实浏览器（已登录 firefly.adobe.com）推送的 sherlockToken。
//
// 3p 生图只认浏览器现场签发、且还在寿命内的 ARP：VM 合成的一律 408，HAR 里
// 的旧 ARP 重放一次后也会 403。所以由登录着的 Edge 每 60s 把当前
// sherlockToken 推进来，是纯服务端出图唯一稳定的 ARP 来源。
//
// Body 支持：{"arp":"..."} / {"cookie":"..."} / 表单 / 裸 cookie 串。
func AdobeARPPush(c *fun.RouteCtx) error {
	if !arpPushAllowed(c) {
		c.RequestCtx.SetStatusCode(403)
		c.RequestCtx.SetContentType("application/json; charset=utf-8")
		c.RequestCtx.WriteString(`{"error":"forbidden"}`) //nolint:errcheck
		return nil
	}
	arp, nonce, uid, warmCookie := arpFromPushBody(c)
	if arp == "" {
		c.RequestCtx.SetStatusCode(400)
		c.RequestCtx.SetContentType("application/json; charset=utf-8")
		c.RequestCtx.WriteString(`{"error":"no arp"}`) //nolint:errcheck
		return nil
	}
	adobe.SetSharedARPFull(arp, nonce, uid)
	adobe.SetSharedARPCookies(warmCookie)
	c.RequestCtx.SetContentType("application/json; charset=utf-8")
	c.RequestCtx.WriteString(`{"ok":true,"len":` + itoa(len(arp)) + `,"nonce":` + itoa(len(nonce)) + `}`) //nolint:errcheck
	return nil
}

// AdobeARPStatus 只读回执：扩展到底有没有在推。
func AdobeARPStatus(c *fun.RouteCtx) error {
	age, n := adobe.SharedARPInfo()
	c.RequestCtx.SetContentType("application/json; charset=utf-8")
	if n == 0 {
		c.RequestCtx.WriteString(`{"set":false}`) //nolint:errcheck
		return nil
	}
	c.RequestCtx.WriteString(`{"set":true,"age_seconds":` + itoa(int(age.Seconds())) + `,"len":` + itoa(n) + `}`) //nolint:errcheck
	return nil
}

func arpPushAllowed(c *fun.RouteCtx) bool {
	if ip := c.RequestCtx.RemoteIP(); ip != nil && ip.IsLoopback() {
		return true
	}
	secret := strings.TrimSpace(os.Getenv("ADOBE_ARP_PUSH_SECRET"))
	if secret == "" {
		return false
	}
	return string(c.RequestCtx.Request.Header.Peek("X-Arp-Secret")) == secret
}

func arpFromPushBody(c *fun.RouteCtx) (arp, nonce, uid, warmCookie string) {
	raw := strings.TrimSpace(string(c.RequestCtx.PostBody()))
	if raw == "" {
		return arpString(string(c.RequestCtx.PostArgs().Peek("arp"))), "", "", ""
	}
	var body struct {
		ARP    string `json:"arp"`
		Cookie string `json:"cookie"`
		Nonce  string `json:"nonce"`
		Token  string `json:"token"`
	}
	if json.Unmarshal([]byte(raw), &body) == nil && (body.ARP != "" || body.Cookie != "") {
		arp = strings.TrimSpace(body.ARP)
		if arp == "" {
			arp = adobe.ARPFromCookie(body.Cookie)
		}
		return arp, strings.TrimSpace(body.Nonce), adobe.ExtractAccountID(strings.TrimSpace(body.Token)), strings.TrimSpace(body.Cookie)
	}
	return arpString(raw), "", "", ""
}

func arpString(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "sherlockToken=") {
		return adobe.ARPFromCookie(s)
	}
	if strings.HasPrefix(s, "eyJ") {
		return s
	}
	return ""
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
