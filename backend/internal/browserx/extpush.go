package browserx

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"github.com/go-rod/rod"
)

// PushExtKeyToCloak 立即把 CapMonster key 推到外部浏览器（CloakBrowser）里的扩展。
// 设置页保存 key 时调用；连不上或扩展不在只记日志，不影响保存。
func PushExtKeyToCloak(ctx context.Context, key string) {
	base := strings.TrimSpace(os.Getenv("FLOW_BROWSER_CDP"))
	if base == "" || strings.TrimSpace(key) == "" {
		return
	}
	ws, err := resolveCDP(base)
	if err != nil {
		log.Printf("[browser] 推送扩展 key 失败: %v", err)
		return
	}
	client, err := dialCloakCDP(ws)
	if err != nil {
		log.Printf("[browser] 推送扩展 key 失败: %v", err)
		return
	}
	browser := rod.New().Client(client)
	if err := browser.Connect(); err != nil {
		log.Printf("[browser] 推送扩展 key 连接失败: %v", err)
		return
	}
	ConfigureCloakExtension(browser, key)
}

// PushExtKeyToCloakAsync 后台推送（不阻塞请求）。
func PushExtKeyToCloakAsync(key string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		PushExtKeyToCloak(ctx, key)
	}()
}
