package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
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
// 规格两种：
//   - 静态代理  socks5://[user:pass@]host:port / http(s)://host:port
//   - cyi-box 提取链接  http://host/v1/proxy?key=pk_...（路径含 /v1/proxy 自动
//     识别）：每次实时取回已实测的 scheme://ip:port，60s 短缓存使同轮生成
//     的多次尝试共享出口。
//
// 来源优先级：settings.upstream_proxy > 环境变量 UPSTREAM_PROXY。
const proxySettingKey = "upstream_proxy"

func upstreamProxySpec(q *store.Queries, cfg *config.Config) string {
	if row, err := q.GetSetting(context.Background(), proxySettingKey); err == nil {
		if v := strings.TrimSpace(row.Value); v != "" {
			return v
		}
	}
	return strings.TrimSpace(cfg.UpstreamProxy)
}

// isExtractSpec cyi-box 提取链接判定：http(s) URL 且路径含 /v1/proxy。
func isExtractSpec(spec string) bool {
	u, err := url.Parse(spec)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") &&
		strings.Contains(u.Path, "/v1/proxy")
}

const (
	proxyExtractTTL     = 60 * time.Second // 短缓存：同轮生成的重试共享出口 IP
	proxyExtractTimeout = 35 * time.Second // cyi-box 提取端点内部最长 ~30s
)

var proxyExtractCache struct {
	mu    sync.Mutex
	spec  string
	proxy string
	at    time.Time
}

// extractProxy 调 cyi-box 提取接口取一个实测活代理（无缓存，调用方自行缓存）。
// 自动追加 host=chatgpt.com：提取端按真实目标做 CONNECT+TLS 探测，
// 取回的是"对 chatgpt 可用"的活代理而非泛泛的握手活。
func extractProxy(ctx context.Context, spec string) (string, error) {
	ctx2, cancel := context.WithTimeout(ctx, proxyExtractTimeout)
	defer cancel()
	u, err := url.Parse(spec)
	if err == nil && u.Query().Get("host") == "" {
		q := u.Query()
		q.Set("host", "chatgpt.com")
		spec = u.String()
	}
	req, err := http.NewRequestWithContext(ctx2, http.MethodGet, spec, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	proxy := strings.TrimSpace(strings.SplitN(string(body), "\n", 2)[0])
	if proxy == "" {
		return "", errors.New("提取接口返回空")
	}
	return proxy, nil
}

// ResolveUpstreamProxy 解析有效出口代理：静态/空原样返回；提取链接返回实测
// 地址（带 60s 缓存）。提取失败向上抛错——不做直连兜底，避免用错出口。
func ResolveUpstreamProxy(ctx context.Context, q *store.Queries, cfg *config.Config) (string, error) {
	spec := upstreamProxySpec(q, cfg)
	if spec == "" || !isExtractSpec(spec) {
		return spec, nil
	}
	proxyExtractCache.mu.Lock()
	defer proxyExtractCache.mu.Unlock()
	if proxyExtractCache.spec == spec && proxyExtractCache.proxy != "" &&
		time.Since(proxyExtractCache.at) < proxyExtractTTL {
		return proxyExtractCache.proxy, nil
	}
	proxy, err := extractProxy(ctx, spec)
	if err != nil {
		return "", err
	}
	proxyExtractCache.spec, proxyExtractCache.proxy, proxyExtractCache.at = spec, proxy, time.Now()
	return proxy, nil
}

// EvictUpstreamProxy 逐出提取缓存：代理链路失败（CONNECT 被拒/超时/出口不可用）
// 时调用，下一次解析重新向提取接口取新出口，避免重试循环复用同一个死代理。
// 静态代理不受影响（不经过缓存）。
func EvictUpstreamProxy() {
	proxyExtractCache.mu.Lock()
	defer proxyExtractCache.mu.Unlock()
	proxyExtractCache.proxy = ""
}

// ---- SystemSvc 代理配置 ----

// GetProxy 当前生效的代理规格（settings 优先，env 兜底）。
func (s *SystemSvc) GetProxy() (dto.ProxyConfigView, error) {
	spec := upstreamProxySpec(s.DB.Q, s.Cfg)
	return dto.ProxyConfigView{Proxy: spec, Extract: isExtractSpec(spec)}, nil
}

// SaveProxy 保存代理规格：空 = 直连（回退 env UPSTREAM_PROXY）。
func (s *SystemSvc) SaveProxy(d dto.SaveProxyDto) error {
	return s.DB.Q.UpsertSetting(context.Background(), store.UpsertSettingParams{
		Key: proxySettingKey, Value: strings.TrimSpace(d.Proxy),
	})
}

// TestProxy 代理连通性拨测：提取链接先实时取活代理（不读缓存，测的就是当下），
// 再经 chatgpt 指纹会话 GET /cdn-cgi/trace 回显出口 IP。proxy 传空串测直连。
func (s *SystemSvc) TestProxy(d dto.TestProxyDto) (dto.ProxyTestView, error) {
	spec := upstreamProxySpec(s.DB.Q, s.Cfg)
	if d.Proxy != nil {
		spec = strings.TrimSpace(*d.Proxy)
	}
	v := dto.ProxyTestView{Spec: spec}
	resolved := spec
	// 提取链接场景：取回后秒级失效是免费池常态——最多重抽 3 次取首个能用的
	draws := 1
	if isExtractSpec(spec) {
		draws = 3
	}
	var lastErr error
	for i := 0; i < draws; i++ {
		if isExtractSpec(spec) {
			p, err := extractProxy(context.Background(), spec)
			if err != nil {
				return v, fun.Error(5001, "提取代理失败："+err.Error())
			}
			resolved = p
			v.Resolved = p
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		exitIP, ms, err := chatgpt.ProbeExit(ctx, resolved)
		cancel()
		if err == nil {
			v.ExitIP, v.LatencyMs = exitIP, ms
			return v, nil
		}
		lastErr = err
	}
	return v, fun.Error(5001, "代理连通失败："+lastErr.Error())
}
