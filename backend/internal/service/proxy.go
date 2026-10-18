package service

import (
	"context"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/vivid2api/backend/internal/config"
	"github.com/cyi-cc/vivid2api/backend/internal/dto"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/chatgpt"
	"github.com/cyi-cc/vivid2api/backend/internal/store"
)

// 上游代理只在「下单」链路生效：Generate/ChatTextStream 的整个会话
// （sentinel 握手/prepare/f.conversation/参考图上传同 session 同出口 IP，
// 保 cf_clearance 有效）；产物下载、账号探测、配额巡检一律直连。
//
// 规格：静态代理 socks5h://[user:pass@]host:port / http(s)://[user:pass@]host:port
// 来源优先级：settings.upstream_proxy > 环境变量 UPSTREAM_PROXY。留空 = 直连。
const proxySettingKey = "upstream_proxy"

func upstreamProxySpec(q *store.Queries, cfg *config.Config) string {
	if row, err := q.GetSetting(context.Background(), proxySettingKey); err == nil {
		if v := strings.TrimSpace(row.Value); v != "" {
			return v
		}
	}
	return strings.TrimSpace(cfg.UpstreamProxy)
}

// 协议嗅探缓存：同 spec 5 分钟内复用，下单重试不重复探测。
var sniffCache struct {
	mu    sync.Mutex
	spec  string
	proto string // "socks5" / "http"
	at    time.Time
}

const sniffTTL = 5 * time.Minute

// sniffHTTPProxy 对 http:// 规格探测网关真实协议：部分供应商（如 cliproxy）
// 标注 http:// 但实际是 socks5 端点——走 HTTP CONNECT 会静默超时。
// 发 socks5 greeting，首字节 0x05 = socks5 → spec 改写 socks5h（代理端解析
// DNS）；否则原样返回。https://（TLS 加密代理）不嗅探。
func sniffHTTPProxy(spec string) string {
	u, err := url.Parse(spec)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return spec
	}
	sniffCache.mu.Lock()
	if sniffCache.spec == spec && time.Since(sniffCache.at) < sniffTTL {
		proto := sniffCache.proto
		sniffCache.mu.Unlock()
		if proto == "socks5" {
			u.Scheme = "socks5h"
			return u.String()
		}
		return spec
	}
	sniffCache.mu.Unlock()

	proto := "http"
	if conn, err := (&net.Dialer{Timeout: 4 * time.Second}).Dial("tcp", u.Host); err == nil {
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err == nil {
			b := make([]byte, 1)
			if _, err := io.ReadFull(conn, b); err == nil && b[0] == 0x05 {
				proto = "socks5"
			}
		}
		conn.Close()
	}
	sniffCache.mu.Lock()
	sniffCache.spec, sniffCache.proto, sniffCache.at = spec, proto, time.Now()
	sniffCache.mu.Unlock()
	if proto == "socks5" {
		u.Scheme = "socks5h"
		return u.String()
	}
	return spec
}

// ResolveUpstreamProxy 返回当前生效的代理规格（空 = 直连），
// http:// 输入经协议嗅探修正为网关真实协议。
func ResolveUpstreamProxy(_ context.Context, q *store.Queries, cfg *config.Config) (string, error) {
	return sniffHTTPProxy(upstreamProxySpec(q, cfg)), nil
}

// ---- SystemSvc 代理配置 ----

// GetProxy 当前生效的代理规格（settings 优先，env 兜底）。
func (s *SystemSvc) GetProxy() (dto.ProxyConfigView, error) {
	return dto.ProxyConfigView{Proxy: upstreamProxySpec(s.DB.Q, s.Cfg)}, nil
}

// SaveProxy 保存代理规格：空 = 直连（回退 env UPSTREAM_PROXY）。
func (s *SystemSvc) SaveProxy(d dto.SaveProxyDto) error {
	return s.DB.Q.UpsertSetting(context.Background(), store.UpsertSettingParams{
		Key: proxySettingKey, Value: strings.TrimSpace(d.Proxy),
	})
}

// TestProxy 代理连通性拨测：经 chatgpt 指纹会话 GET /cdn-cgi/trace
// 回显出口 IP。proxy 传空串测直连。
func (s *SystemSvc) TestProxy(d dto.TestProxyDto) (dto.ProxyTestView, error) {
	spec := upstreamProxySpec(s.DB.Q, s.Cfg)
	if d.Proxy != nil {
		spec = strings.TrimSpace(*d.Proxy)
	}
	v := dto.ProxyTestView{Spec: spec}
	resolved := sniffHTTPProxy(spec)
	if resolved != spec {
		v.Resolved = resolved
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	exitIP, ms, err := chatgpt.ProbeExit(ctx, resolved)
	if err != nil {
		return v, fun.Error(5001, "代理连通失败："+err.Error())
	}
	v.ExitIP, v.LatencyMs = exitIP, ms
	return v, nil
}
