package adobe

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
)

// sherlockEmbedded 编译期打进二进制的 sherlock SDK（Amsterdam
// sherlock.min.js），直接用本地副本，不做线上抓取——部署环境
// 到 commerce.adobe.com 偶发不通。
//
//go:embed sherlock.min.js
var sherlockEmbedded string

// sherlockUA 与 FF152 DOM 形状表一致——realm 内部是按 Firefox 建的，UA 必须说 Firefox。
const sherlockUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:152.0) Gecko/20100101 Firefox/152.0"

// maxARPStrikes 连续几个新铸 ARP 会话都被 408 后停止在本号上耗时间。
// 每个 VM 会话铸造要几十秒，408 是动态风控，多试无益——2 个就换号。
const maxARPStrikes = 2

// 同一条 ARP 上 408 的退避重试：真实浏览器实测同一会话先 408 再 200，
// 一次 408 不代表会话已死。
const (
	adobe408Retries = 3
	adobe408Backoff = 8 * time.Second
)

// ErrARPDead 连续 maxARPStrikes 个新铸 VM ARP 会话都被 408。包着
// ErrSession408（不是 ErrAuth）——408 是风控/负载，不是凭据失效，调用方
// 应冷却换号而不是判死号。
var ErrARPDead = fmt.Errorf("%w: 连续%d个ARP会话均被408", ErrSession408, maxARPStrikes)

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

	mu      sync.Mutex
	arps    map[int64]*arpEntry
	tokens  map[int64]cachedToken
	strikes map[int64]int
}

type arpEntry struct {
	mu            sync.Mutex
	sess          *waa.SherlockSession
	cookieStrikes int // cookie 自带 sherlockToken 被 408 的次数
	// 最近一条铸好的 ARP + 产出时间：一条活 ARP 在寿命内能连出多张图，
	// 复用可把 25–30s 的铸造降到 0；408 时立即失效重铸。
	last   *waa.SherlockResult
	lastAt time.Time
}

// clearWarmARP 作废该号缓存的热 ARP。
func (p *Pool) clearWarmARP(id int64) {
	p.mu.Lock()
	entry := p.arps[id]
	p.mu.Unlock()
	if entry == nil {
		return
	}
	entry.mu.Lock()
	entry.last, entry.lastAt = nil, time.Time{}
	entry.mu.Unlock()
}

type cachedToken struct {
	token   string // clio/firefly 通道:账号资料、积分探测
	express string // projectx_webapp:3p 通道(上传/提交/轮询)
	exp     time.Time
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
func (p *Pool) accessToken(ctx context.Context, rt AccountRuntime, force bool) (cachedToken, error) {
	if !force {
		p.mu.Lock()
		c := p.tokens[rt.ID]
		p.mu.Unlock()
		if c.token != "" && time.Until(c.exp) > 5*time.Minute {
			return c, nil
		}
	}
	res, err := p.clientFor(rt.Proxy).ExchangeCookie(ctx, rt.Cookie)
	if err != nil {
		return cachedToken{}, err
	}
	ct := cachedToken{token: res.AccessToken, express: res.ExpressToken}
	if ct.express == "" {
		ct.express = res.AccessToken
	}
	ct.exp = tokenExpiry(res.AccessToken, res.ExpiresIn)
	p.mu.Lock()
	p.tokens[rt.ID] = ct
	p.mu.Unlock()
	return ct, nil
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

// sherlockSource 直接用编译期内嵌的 SDK 副本，不联网。
func (p *Pool) sherlockSource() (string, error) {
	if len(sherlockEmbedded) < 10_000 {
		return "", errors.New("内嵌 sherlock.min.js 缺失")
	}
	return sherlockEmbedded, nil
}

// arpWarmWait 新会话暖机上限:Arkose 挑战在 VM 里异步跑,过早 Extract 的
// token 缺 ark 段,提交必被 408。ark+bfp+pow 齐了就放行,不等满。
const arpWarmWait = 45 * time.Second

// arpExtractTimeout 单次 Extract 的硬超时。Extract 无 ctx，VM 里一个长任务
// 就能把它阻塞几分钟；超时后直接销毁会话换号。
const arpExtractTimeout = 15 * time.Second

// extractWithTimeout 给无 ctx 的 Extract 套一层超时；结果缓冲 1，超时后
// 阻塞的 goroutine 最终返回也不会泄漏。
func extractWithTimeout(sess *waa.SherlockSession, d time.Duration) (*waa.SherlockResult, error) {
	type out struct {
		res *waa.SherlockResult
		err error
	}
	ch := make(chan out, 1)
	go func() {
		res, err := sess.Extract()
		ch <- out{res, err}
	}()
	select {
	case v := <-ch:
		return v.res, v.err
	case <-time.After(d):
		return nil, errors.New("ARP extract 超时（VM 事件循环卡住）")
	}
}

// arpValue 取该账号当前 warm 会话的最新 ARP（sherlockToken）；没有会话时
// 新起一条 VM。每个号一条会话，互不共享。返回整条结果——Cookie 要跟
// ARP 一起提交，服务端按 cookie 里的 forter 设备校验会话归属。
func (p *Pool) arpValue(ctx context.Context, rt AccountRuntime) (*waa.SherlockResult, string, error) {
	p.mu.Lock()
	entry := p.arps[rt.ID]
	if entry == nil {
		entry = &arpEntry{}
		p.arps[rt.ID] = entry
	}
	p.mu.Unlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()

	// 复用手上的热 ARP：一直用到被上游拒（408）为止，不做时间窗口。
	// 上游 408 时 clearWarmARP + 重铸；403 是额度/权限，不动缓存。
	if entry.last != nil && strings.TrimSpace(entry.last.Token) != "" {
		return entry.last, "warm", nil
	}

	// 纯协议优先:cookie 自带 sherlockToken(真实浏览器会话)直接用,零暖机；
	// 被 408 两次以上才退化。
	if entry.sess == nil && entry.cookieStrikes < 2 {
		if arp := ARPFromCookie(rt.Cookie); arp != "" {
			return &waa.SherlockResult{Token: arp, Cookies: rt.Cookie}, "cookie", nil
		}
	}
	// 其次用浏览器扩展推来的热 ARP——它是登录着的 Edge 现场签发的，3p 端点
	// 只认这种；VM 合成的一律 408。提交要配推送方的全量 forter 会话 cookie
	// (与 arp.ftr 同设备),账号旧 cookie 会被判无归属。
	if entry.sess == nil {
		if arp := sharedARPValue(); arp != "" {
			return &waa.SherlockResult{Token: refreshARPTimestamp(arp), Cookies: sharedARPCookies(rt.Cookie)}, "shared", nil
		}
	}
	fresh := false
	if entry.sess == nil {
		src, err := p.sherlockSource()
		if err != nil {
			return nil, "", err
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
			return nil, "", fmt.Errorf("ARP 会话铸造失败: %w", err)
		}
		if res == nil || strings.TrimSpace(res.Token) == "" {
			sess.Close()
			return nil, "", errors.New("ARP 会话铸造未产出 token")
		}
		entry.sess = sess
		fresh = true
	}

	// 新会话等 ark+bfp 齐了立即放行;老会话直接取最新
	deadline := time.Now().Add(arpWarmWait)
	var last *waa.SherlockResult
	for {
		// Extract 会阻塞在 VM 事件循环上（forter pow/arkose 长任务），外层
		// deadline 根本轮不到——实测卡过 6 分钟。这里给单次 Extract 硬超时，
		// 超时即销毁会话并换号，绝不让一个卡死的 VM 拖住整个请求。
		res, err := extractWithTimeout(entry.sess, arpExtractTimeout)
		if err != nil {
			entry.sess.Close()
			entry.sess = nil
			return nil, "", fmt.Errorf("ARP extract 失败: %w", err)
		}
		if strings.TrimSpace(res.Token) != "" {
			last = res
			// forter 的 pow 没解出来时 ftr 会停在 "..._31ck__tt"（pow 段空）。
			// 这种 ARP 提交必 408，必须等到 pow 段落地再放行。
			if !fresh || (res.Arkose != "" && res.BFP != "" && arpHasPow(res.Token)) {
				entry.last, entry.lastAt = res, time.Now()
				return res, "vm", nil
			}
		}
		if time.Now().After(deadline) {
			if last != nil && arpHasPow(last.Token) {
				entry.last, entry.lastAt = last, time.Now()
				return last, "vm", nil
			}
			return nil, "", errors.New("ARP 会话暖机超时（ark/bfp/pow 未齐）")
		}
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// submitKeepCookies 提交时要带的账号 cookie 白名单——与浏览器真实提交一致;
// VM 会话罐里的 forter/arkose 等全量并入(同名以 VM 新值为准)。
var submitKeepCookies = map[string]bool{
	"ims_sid": true, "s_ims": true, "RDC": true, "demdex": true,
	"relay": true, "ftrset": true, "locale": true,
	"forterToken": true, "forter": true,
	"arkose": true, "bfp": true, "sherlockToken": true, "ff_session_guid": true,
}

// submitCookie 组装提交的 Cookie 头:账号白名单 cookie + ARP 会话自身产出的
// vendor cookie——没有它们上游把 ARP 判成无归属会话直接 408。
func submitCookie(accountCookie, sessionCookies string) string {
	type kv struct{ k, v string }
	seen := map[string]int{}
	var merged []kv
	push := func(raw string, whitelist bool) {
		for _, part := range strings.Split(raw, ";") {
			part = strings.TrimSpace(part)
			eq := strings.IndexByte(part, '=')
			if eq <= 0 {
				continue
			}
			name, val := part[:eq], part[eq+1:]
			if whitelist && !submitKeepCookies[name] {
				continue
			}
			if idx, ok := seen[name]; ok {
				merged[idx].v = val // 同名 VM 值覆盖
				continue
			}
			seen[name] = len(merged)
			merged = append(merged, kv{name, val})
		}
	}
	push(accountCookie, true)
	push(sessionCookies, true)
	var b strings.Builder
	for i, c := range merged {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(c.k)
		b.WriteByte('=')
		b.WriteString(c.v)
	}
	return b.String()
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
		} else {
			entry.cookieStrikes++ // cookie 自带 ARP 被拒——升 VM 铸造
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
	rt.Cookie = CredCookie(rt.Cookie)
	client := p.clientFor(rt.Proxy)
	tok, err := p.accessToken(ctx, rt, false)
	if err != nil {
		return nil, "", fmt.Errorf("cookie 换 token 失败: %w", err)
	}
	// 3p 通道(上传/提交/轮询)用 clio token——_t_submit2k 真实 200 配方:
	// x-api-key/x-product=clio-playground-web + firefly origin + 会话 cookie。
	token := tok.token

	// 浏览器扩展已推来该账号的热 ARP+nonce：直接用，跳过 25s 的 VM 铸造。
	if sArp, _ := SharedARPForToken(token); sArp != "" {
		ck := submitCookie(rt.Cookie, "")
		data, meta, gerr := client.GenerateImage(ctx, token, sArp, ck, modelID, prompt, ratio, resolution, nil, true)
		if gerr == nil {
			p.clearStrikes(rt.ID)
			return data, imageMIME(data, meta), nil
		}
		// 失败（多半是会话过期）：作废推送值，回落到正常铸造路径。
		ClearSharedARP()
	}

	// 先铸/取 ARP 会话——上传与提交都要带它的 forter cookie。
	sres, arpSrc, err := p.arpValue(ctx, rt)
	if err != nil {
		return nil, "", err
	}
	ck := submitCookie(rt.Cookie, sres.Cookies)

	var blobIDs []string
	tokenRefreshed := false
	for _, ref := range refs {
		id, upErr := client.UploadImageWithCookie(ctx, token, ck, ref.Data, ref.MIME)
		if upErr != nil && errors.Is(upErr, ErrAuth) && !tokenRefreshed {
			tokenRefreshed = true
			if t, terr := p.accessToken(ctx, rt, true); terr == nil {
				token = t.token
				id, upErr = client.UploadImageWithCookie(ctx, token, ck, ref.Data, ref.MIME)
			}
		}
		if upErr != nil {
			return nil, "", upErr
		}
		blobIDs = append(blobIDs, id)
	}

	for attempt := 0; attempt < maxARPStrikes; attempt++ {
		sres, arpSrc, err = p.arpValue(ctx, rt)
		if err != nil {
			return nil, "", err
		}
		ck = submitCookie(rt.Cookie, sres.Cookies)

		// 408 是上游把"会话冷启动/过载"伪装成的拒绝：真实浏览器同一条 ARP
		// 也会先吃 408、下一轮才 200。同 ARP 退避重试几轮再换会话——一次
		// 408 就销毁 ARP/记打击会把本可成功的请求误判成死号。
		var data []byte
		var meta map[string]any
		for retry := 0; ; retry++ {
			data, meta, err = client.GenerateImage(ctx, token, sres.Token, ck, modelID, prompt, ratio, resolution, blobIDs, true)
			if err == nil {
				p.clearStrikes(rt.ID)
				return data, imageMIME(data, meta), nil
			}
			if errors.Is(err, ErrSession408) && retry < adobe408Retries-1 && ctx.Err() == nil {
				select {
				case <-ctx.Done():
					return nil, "", ctx.Err()
				case <-time.After(time.Duration(retry+1) * adobe408Backoff):
				}
				continue
			}
			break
		}
		if errors.Is(err, ErrSession408) {
			if arpSrc == "shared" {
				// 扩展推来的会话已死：作废即可，不把锅算到号头上；等扩展推新的。
				ClearSharedARP()
				continue
			}
			// 缓存的热 ARP 被拒：立即失效，下一轮重铸（否则会一直复用死 token）。
			p.clearWarmARP(rt.ID)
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
			token = t.token
			continue // 新 token 配当前 warm 会话再提交一次
		}
		return nil, "", err
	}
	return nil, "", ErrARPDead
}

// arpHasPow 判断 sherlockToken 的 ftr 里是否已经带 forter pow 解。
// ftr 布局 <dev>_<ms>_<pid>_<grade>_31ck_<pow>_tt。注意两种坏形态：
//   - "..._31ck__tt"   pow 段为空
//   - "..._31ck_tt"    pow 段整个缺失，只剩 6 段
//
// 后者会让 parts[5] 拿到尾部的 "tt"，只判空会误放行，所以必须要求 7 段、
// 末段是 tt、pow 段带 -v2。
func arpHasPow(token string) bool {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil {
		return false
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	ftr, _ := m["ftr"].(string)
	parts := strings.Split(ftr, "_")
	if len(parts) < 7 || strings.TrimSpace(parts[6]) != "tt" {
		return false
	}
	return strings.Contains(parts[5], "-v2")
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
