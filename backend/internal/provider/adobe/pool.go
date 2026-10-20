package adobe

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cyi-cc/vivid2api/backend/internal/waa"
)

// sherlockSourceURL 是 sherlock.min.js 的线上地址（firefly 页面注入的
// Amsterdam SDK）。运行时抓取并缓存在 WorkDir，过期重抓。
const sherlockSourceURL = "https://commerce.adobe.com/amsterdam/sdk/sherlock.min.js"

// sherlockEmbedded 编译期打进二进制的兜底 SDK：线上拉取失败（CDN EOF/
// 网络不通）、本地无缓存时使用，保证 sherlock 链路不直接死。
//
//go:embed sherlock.min.js
var sherlockEmbedded string

// sherlockCacheAge 本地缓存的 sherlock.min.js 保鲜期。
const sherlockCacheAge = 24 * time.Hour

// sherlockUA 与铸造页一致（mint 工具实测过的 Edge UA）。
const sherlockUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36 Edg/136.0.0.0"

// maxARPStrikes 连续几个新铸 ARP 会话都被 408 后判死号。
const maxARPStrikes = 3

// ErrARPDead 连续 maxARPStrikes 个新铸 VM ARP 会话都被 408 —— 账号在
// sherlock 风控里已经烂了，判死。包着 ErrAuth，按 auth 类处置。
var ErrARPDead = fmt.Errorf("%w: 连续%d个ARP会话均被408", ErrAuth, maxARPStrikes)

// AccountRuntime 一次转发需要的账号上下文。
type AccountRuntime struct {
	ID      int64
	Cookie  string // 解密后的 Adobe cookie 头串
	Proxy   string
	WorkDir string // sherlock.min.js 等缓存目录
}

// Blob 参考图。
type Blob struct {
	MIME string
	Data []byte
}

// MaxReferenceImages Adobe 单单参考图上限。
const MaxReferenceImages = 6

// ProbeResult 探测回执。
type ProbeResult struct {
	Email          string
	DisplayName    string
	Plan           string
	Remaining      int
	RemainingKnown bool
}

// Pool 账号级门面：每个账号一条 warm sherlock VM（ARP 会话与号绑定、互不共享）
// + access token 缓存 + 连续 408 打击计数。
type Pool struct {
	apiKey string

	mu       sync.Mutex
	arps     map[int64]*arpEntry
	tokens   map[int64]cachedToken
	strikes  map[int64]int
	srcCache struct {
		js  string
		at  time.Time
		err error
	}
}

type arpEntry struct {
	mu   sync.Mutex
	sess *waa.SherlockSession
}

type cachedToken struct {
	token string
	exp   time.Time
}

func NewPool(apiKey string) *Pool {
	return &Pool{
		apiKey:  apiKey,
		arps:    map[int64]*arpEntry{},
		tokens:  map[int64]cachedToken{},
		strikes: map[int64]int{},
	}
}

func (p *Pool) clientFor(proxy string) *Client {
	return NewClient(p.apiKey, proxy)
}

// EvictAccount 账号删除/判死时清掉它的会话与 token 缓存。
func (p *Pool) EvictAccount(id int64) {
	p.mu.Lock()
	entry := p.arps[id]
	delete(p.arps, id)
	delete(p.tokens, id)
	delete(p.strikes, id)
	p.mu.Unlock()
	if entry != nil {
		entry.mu.Lock()
		if entry.sess != nil {
			entry.sess.Close()
			entry.sess = nil
		}
		entry.mu.Unlock()
	}
}

// accessToken 取/铸 access token。JWT 距过期 <5min 视为失效重铸；
// force=true 跳过缓存直接换。
func (p *Pool) accessToken(ctx context.Context, rt AccountRuntime, force bool) (string, error) {
	if !force {
		p.mu.Lock()
		c := p.tokens[rt.ID]
		p.mu.Unlock()
		if c.token != "" && time.Until(c.exp) > 5*time.Minute {
			return c.token, nil
		}
	}
	res, err := p.clientFor(rt.Proxy).ExchangeCookie(ctx, rt.Cookie)
	if err != nil {
		return "", err
	}
	exp := tokenExpiry(res.AccessToken, res.ExpiresIn)
	p.mu.Lock()
	p.tokens[rt.ID] = cachedToken{token: res.AccessToken, exp: exp}
	p.mu.Unlock()
	return res.AccessToken, nil
}

func tokenExpiry(token string, expiresIn int) time.Time {
	if exp, _ := decodeJWTPayload(token)["exp"].(float64); exp > 0 {
		return time.Unix(int64(exp), 0)
	}
	if expiresIn > 0 {
		return time.Now().Add(time.Duration(expiresIn) * time.Second)
	}
	return time.Now().Add(time.Hour)
}

// sherlockSource 取 sherlock.min.js：内存 → WorkDir 磁盘缓存 → 线上抓取。
func (p *Pool) sherlockSource(ctx context.Context, rt AccountRuntime) (string, error) {
	p.mu.Lock()
	if p.srcCache.js != "" && time.Since(p.srcCache.at) < sherlockCacheAge {
		js := p.srcCache.js
		p.mu.Unlock()
		return js, nil
	}
	p.mu.Unlock()

	path := filepath.Join(rt.WorkDir, "sherlock.min.js")
	if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) < sherlockCacheAge {
		if raw, err := os.ReadFile(path); err == nil && len(raw) > 10_000 {
			p.mu.Lock()
			p.srcCache.js, p.srcCache.at = string(raw), info.ModTime()
			p.mu.Unlock()
			return string(raw), nil
		}
	}
	js, err := fetchSherlockJS(ctx, rt.Proxy)
	if err != nil {
		// 抓不动先用旧磁盘缓存兜底（哪怕已过期），最后退回内嵌版。
		if raw, rerr := os.ReadFile(path); rerr == nil && len(raw) > 10_000 {
			return string(raw), nil
		}
		if len(sherlockEmbedded) > 10_000 {
			return sherlockEmbedded, nil
		}
		return "", fmt.Errorf("拉取 sherlock.min.js 失败: %w", err)
	}
	_ = os.MkdirAll(rt.WorkDir, 0o755)
	_ = os.WriteFile(path, []byte(js), 0o644)
	p.mu.Lock()
	p.srcCache.js, p.srcCache.at = js, time.Now()
	p.mu.Unlock()
	return js, nil
}

// fetchSherlockJS 走代理拉 SDK 源码（静态 CDN 文件，无指纹敏感）。
func fetchSherlockJS(ctx context.Context, proxy string) (string, error) {
	transport := &http.Transport{}
	if proxy != "" {
		if u, err := url.Parse(proxy); err == nil {
			transport.Proxy = http.ProxyURL(u)
		}
	}
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sherlockSourceURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", sherlockUA)
	req.Header.Set("Referer", "https://firefly.adobe.com/")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("sherlock sdk http %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if !strings.Contains(string(raw[:min(len(raw), 4096)]), "SherlockSdk") {
		return "", errors.New("sherlock sdk 内容不符合预期")
	}
	return string(raw), nil
}

// arpWarmWait 新会话暖机上限:Arkose 挑战在 VM 里异步跑,过早 Extract 的
// token 缺 ark 段,提交必被 408。轮询到有 ark 或超时(到时还是拿去试)。
const arpWarmWait = 100 * time.Second

// arpValue 取该账号当前 warm 会话的最新 ARP（sherlockToken）；没有会话时
// 新起一条 VM。每个号一条会话，互不共享。
func (p *Pool) arpValue(ctx context.Context, rt AccountRuntime) (string, error) {
	p.mu.Lock()
	entry := p.arps[rt.ID]
	if entry == nil {
		entry = &arpEntry{}
		p.arps[rt.ID] = entry
	}
	p.mu.Unlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()
	fresh := false
	if entry.sess == nil {
		src, err := p.sherlockSource(ctx, rt)
		if err != nil {
			return "", err
		}
		res, sess, err := waa.SherlockStart(ctx, waa.SherlockOptions{
			SherlockJS:  src,
			SeedCookies: rt.Cookie,
			PageURL:     "https://firefly.adobe.com/",
			ClientID:    clioClientID,
			UserAgent:   sherlockUA,
			Proxy:       rt.Proxy,
		})
		if err != nil {
			return "", fmt.Errorf("ARP 会话铸造失败: %w", err)
		}
		if res == nil || strings.TrimSpace(res.Token) == "" {
			sess.Close()
			return "", errors.New("ARP 会话铸造未产出 token")
		}
		entry.sess = sess
		fresh = true
	}

	// 新会话先暖机:轮询 Extract 等 Arkose 段就位;老会话直接取最新
	deadline := time.Now().Add(arpWarmWait)
	var last *waa.SherlockResult
	for {
		res, err := entry.sess.Extract()
		if err != nil {
			entry.sess.Close()
			entry.sess = nil
			return "", fmt.Errorf("ARP extract 失败: %w", err)
		}
		if strings.TrimSpace(res.Token) != "" {
			last = res
			if !fresh || res.Arkose != "" || time.Now().After(deadline) {
				return res.Token, nil
			}
		}
		if time.Now().After(deadline) {
			if last != nil {
				return last.Token, nil
			}
			return "", errors.New("ARP 会话暖机超时且无 token")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// dropSession 408 时调用：销毁该号当前 ARP 会话并累计打击数，返回是否判死。
func (p *Pool) dropSession(id int64) (dead bool) {
	p.mu.Lock()
	entry := p.arps[id]
	p.strikes[id]++
	dead = p.strikes[id] >= maxARPStrikes
	p.mu.Unlock()
	if entry != nil {
		entry.mu.Lock()
		if entry.sess != nil {
			entry.sess.Close()
			entry.sess = nil
		}
		entry.mu.Unlock()
	}
	return dead
}

func (p *Pool) clearStrikes(id int64) {
	p.mu.Lock()
	p.strikes[id] = 0
	p.mu.Unlock()
}

// Probe 探测 cookie：换 token → 账号资料 → 积分余额。
func (p *Pool) Probe(ctx context.Context, cookie, proxy string) (*ProbeResult, error) {
	client := p.clientFor(proxy)
	res, err := client.ExchangeCookie(ctx, cookie)
	if err != nil {
		return nil, err
	}
	out := &ProbeResult{}
	if prof, err := client.FetchAccountProfile(ctx, res.AccessToken); err == nil {
		out.Email = strings.TrimSpace(stringValue(prof["email"]))
		out.DisplayName = strings.TrimSpace(stringValue(prof["display_name"]))
	}
	if bal, err := client.FetchCreditsBalance(ctx, res.AccessToken); err == nil && bal != nil {
		if unknown, _ := bal["unknown"].(bool); !unknown {
			if r, ok := bal["remaining"].(int); ok {
				out.Remaining = r
				out.RemainingKnown = true
			}
			out.Plan = strings.TrimSpace(stringValue(bal["plan"]))
		}
	}
	return out, nil
}

// Generate 一次完整生成：token（含401后cookie重铸一次）→ 参考图上传 →
// ARP 提交，408 换会话重铸，连续 maxARPStrikes 次 408 判死号。
// 返回图片字节 + MIME。
func (p *Pool) Generate(ctx context.Context, rt AccountRuntime, modelID, prompt, ratio, resolution string, refs []Blob) ([]byte, string, error) {
	if len(refs) > MaxReferenceImages {
		return nil, "", fmt.Errorf("参考图最多 %d 张（当前 %d 张）", MaxReferenceImages, len(refs))
	}
	client := p.clientFor(rt.Proxy)
	token, err := p.accessToken(ctx, rt, false)
	if err != nil {
		return nil, "", fmt.Errorf("cookie 换 token 失败: %w", err)
	}

	var blobIDs []string
	tokenRefreshed := false
	for _, ref := range refs {
		id, upErr := client.UploadImage(ctx, token, ref.Data, ref.MIME)
		if upErr != nil && errors.Is(upErr, ErrAuth) && !tokenRefreshed {
			tokenRefreshed = true
			if t, terr := p.accessToken(ctx, rt, true); terr == nil {
				token = t
				id, upErr = client.UploadImage(ctx, token, ref.Data, ref.MIME)
			}
		}
		if upErr != nil {
			return nil, "", upErr
		}
		blobIDs = append(blobIDs, id)
	}

	for attempt := 0; attempt < maxARPStrikes; attempt++ {
		arp, err := p.arpValue(ctx, rt)
		if err != nil {
			return nil, "", err
		}
		data, meta, err := client.GenerateImage(ctx, token, arp, modelID, prompt, ratio, resolution, blobIDs, true)
		if err == nil {
			p.clearStrikes(rt.ID)
			return data, imageMIME(data, meta), nil
		}
		if errors.Is(err, ErrSession408) {
			if p.dropSession(rt.ID) {
				return nil, "", ErrARPDead
			}
			continue // 换一条新铸 VM 会话再试
		}
		if errors.Is(err, ErrAuth) && !errors.Is(err, ErrNotEntitled) && !tokenRefreshed {
			tokenRefreshed = true
			t, terr := p.accessToken(ctx, rt, true)
			if terr != nil {
				return nil, "", fmt.Errorf("cookie 换 token 失败: %w", terr)
			}
			token = t
			continue // 新 token 配当前 warm 会话再提交一次
		}
		return nil, "", err
	}
	return nil, "", ErrARPDead
}

// imageMIME 按魔数嗅探产物类型（上游 Content-Type 不可信），默认 png。
func imageMIME(data []byte, meta map[string]any) string {
	if len(data) >= 4 && data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4E && data[3] == 0x47 {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "image/jpeg"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return "image/gif"
	}
	return "image/png"
}
