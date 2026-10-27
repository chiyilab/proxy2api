package browserx

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// OpenCloakPage 通过 CloakBrowser(CDP) 打开一个带指定 cookie 的页面。
// cookie 为 "k=v; k2=v2" 形式（登录导出的那种）。
func OpenCloakPage(ctx context.Context, cookieHeader string) (*rod.Page, error) {
	base := strings.TrimSpace(os.Getenv("FLOW_BROWSER_CDP"))
	if base == "" {
		return nil, fmt.Errorf("browserx: FLOW_BROWSER_CDP 未配置")
	}
	ws, err := resolveCDP(base)
	if err != nil {
		return nil, err
	}
	client, err := dialCloakCDP(ws)
	if err != nil {
		return nil, err
	}
	browser := rod.New().Client(client)
	if err := browser.Connect(); err != nil {
		return nil, err
	}
	page, cleanup, err := newIsolatedPage(ctx, browser)
	if err != nil {
		return nil, err
	}
	_ = cleanup

	// 注入 cookie：用 URL 形式设置，避免 __Secure- 前缀 cookie 因缺 Secure
	// 属性被 CDP 判为 Invalid cookie fields。
	var cookies []*proto.NetworkCookieParam
	for _, kv := range strings.Split(cookieHeader, ";") {
		kv = strings.TrimSpace(kv)
		idx := strings.Index(kv, "=")
		if idx <= 0 {
			continue
		}
		name, val := kv[:idx], kv[idx+1:]
		if name == "" || strings.ContainsAny(name, " \t") {
			continue
		}
		cookies = append(cookies, &proto.NetworkCookieParam{
			Name: name, Value: val, URL: "https://flow.google.com/",
		})
	}
	if len(cookies) > 0 {
		if err := (proto.NetworkSetCookies{Cookies: cookies}).Call(page); err != nil {
			return nil, fmt.Errorf("browserx: 注入 cookie 失败: %w", err)
		}
	}
	_ = time.Now
	return page, nil
}
