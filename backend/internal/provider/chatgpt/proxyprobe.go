package chatgpt

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// ProbeExit 出口连通性拨测：经同款指纹会话 GET chatgpt.com/cdn-cgi/trace，
// 回显出口 IP 与耗时。proxy 空 = 测直连。
func ProbeExit(ctx context.Context, proxy string) (exitIP string, latencyMs int64, err error) {
	b, err := NewBrowserWithProxy(proxy)
	if err != nil {
		return "", 0, err
	}
	defer b.Close()
	req, err := b.newReq("GET", "https://chatgpt.com/cdn-cgi/trace")
	if err != nil {
		return "", 0, err
	}
	req.AddHeader("User-Agent", ChromeUA)
	start := time.Now()
	resp, err := req.SendWithContext(ctx)
	if err != nil {
		return "", 0, err
	}
	defer resp.Close()
	ms := time.Since(start).Milliseconds()
	if resp.StatusCode() != 200 {
		return "", ms, fmt.Errorf("HTTP %d", resp.StatusCode())
	}
	for _, line := range strings.Split(string(resp.Body()), "\n") {
		if strings.HasPrefix(line, "ip=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "ip=")), ms, nil
		}
	}
	return "", ms, nil
}
