package browserx

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// resolveCDP 把 http(s)://host:port 形式的 CDP 地址解析成可直接连接的 ws URL。
//
// CloakBrowser 的 cloakserve 返回的 webSocketDebuggerUrl 里主机名是 127.0.0.1，
// 在容器网络里不可达，所以这里要把 host 替换成我们实际请求的 host:port。
func resolveCDP(base string) (string, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasPrefix(base, "ws://") || strings.HasPrefix(base, "wss://") {
		return base, nil
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("browserx: 非法 CDP 地址 %q", base)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(base + "/json/version")
	if err != nil {
		return "", fmt.Errorf("browserx: CDP 探测失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var v struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.Unmarshal(raw, &v); err != nil || v.WebSocketDebuggerURL == "" {
		return "", fmt.Errorf("browserx: CDP /json/version 无 webSocketDebuggerUrl: %s", truncateForErr(string(raw), 200))
	}
	ws, err := url.Parse(v.WebSocketDebuggerURL)
	if err != nil {
		return "", err
	}
	// 保留 path，替换 host 与 scheme
	ws.Host = u.Host
	if u.Scheme == "https" {
		ws.Scheme = "wss"
	} else {
		ws.Scheme = "ws"
	}
	return ws.String(), nil
}

func truncateForErr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
