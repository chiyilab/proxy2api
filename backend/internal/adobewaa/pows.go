// Arkose /pows/* 纯协议自解 —— 浏览器流程的 Go 版:
//
//  1. GET  /pows/setup?session_token=<sid>    → pow_token + sequence(worker js) + work_config
//  2. goja 里跑官方 worker,btoa 拦截第一个长 latin1 输入 = utf16le(transform(answers))
//  3. 并行 sha512 暴破每个 split 的 nonce(Go 原生,比 node 快)
//  4. 再跑 worker 拿 finalTransform = transform([...j, z])
//  5. POST /pows/started|split|check 推进轮次直到 action=challenge|done
package adobewaa

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/cyi-cc/vivid2api/backend/internal/waa/goja"
)

const arkEnfRef = "https://arks-client.adobe.com/v2/4.6.1/enforcement.6d450e22d179b1343143a539d5b90815.html"

type powSetup struct {
	PowToken   string `json:"pow_token"`
	Sequence   string `json:"sequence"`
	URL        string `json:"url"` // pow frame 地址 —— 真 referer
	WorkType   any    `json:"work_type"`
	Timeout    any    `json:"timeout"`
	WorkConfig struct {
		Seed          json.RawMessage `json:"seed"`
		StartingNonce int64           `json:"starting_nonce"`
		ReportSplits  []int           `json:"report_splits"`
		Splits        []struct {
			TargetHash string `json:"target_hash"`
		} `json:"splits"`
		Count int `json:"count"` // type=0 leading 变体:hash 前导零个数
	} `json:"work_config"`
}

func (m *sherlockMint) arkReq(method, u string, headers map[string]string, body string) (int, []byte, error) {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	// 真 Edge 全量带的头 —— sec-ch-ua/UA/accept,缺失会被风控标记
	if req.Header.Get("User-Agent") == "" && m.opts.UserAgent != "" {
		req.Header.Set("User-Agent", m.opts.UserAgent)
	}
	if req.Header.Get("Sec-Ch-Ua") == "" {
		req.Header.Set("Sec-Ch-Ua", `"Microsoft Edge";v="155", "Chromium";v="155", "Not(A:Brand";v="24"`)
	}
	if req.Header.Get("Sec-Ch-Ua-Mobile") == "" {
		req.Header.Set("Sec-Ch-Ua-Mobile", "?0")
	}
	if req.Header.Get("Sec-Ch-Ua-Platform") == "" {
		req.Header.Set("Sec-Ch-Ua-Platform", `"Windows"`)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "*/*")
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, nil
}

// jsonNoEsc:JSON.stringify 同构 —— 不转义 <>&(json.Marshal 会转)
func jsonNoEsc(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(b.String(), "\n")
}

// utf16Base64Str:Buffer.from(s,'utf16le').toString('base64') 同构
// s 必须是归一化 JSON 文本(goja JSON.stringify 产出,键序与浏览器一致)
func utf16Base64Str(s string) string {
	u16 := utf16.Encode([]rune(s))
	b := make([]byte, 0, len(u16)*2)
	for _, c := range u16 {
		b = append(b, byte(c), byte(c>>8))
	}
	return base64.StdEncoding.EncodeToString(b)
}

// splitChunks:h 按 ceil(len/n) 连续切块(node: b(h,n))
func splitChunks(h string, n int) []string {
	if n < 1 {
		n = 1
	}
	x := int(math.Ceil(float64(len(h)) / float64(n)))
	var out []string
	for e := 0; e < len(h)-1; e += x {
		end := e + x
		if end > len(h) {
			end = len(h)
		}
		out = append(out, h[e:end])
	}
	return out
}

// ---- Arkose pow transform —— 官方 worker 算法的 Go 复刻(powsolver.mjs) ----
// j = transform(answers):String(v) → charcode+4 → digit→chr(0x21+d)/letter→code
// → XT 置换×3 → 半 swap;h = b64(utf16le(JSON.stringify(j)))

var arkXT = []byte{
	0x4e, 0x2a, 0x11, 0x5b, 0x3, 0x45, 0x3a, 0x48, 0x1d, 0x37, 0x62, 0x54, 0x26, 0x57, 0xa, 0x33,
	0x3f, 0x6, 0x21, 0xc, 0x28, 0x2, 0x4b, 0x19, 0x5f, 0x32, 0x3d, 0x44, 0x25, 0xf, 0xe, 0x63,
	0x2c, 0x35, 0xd, 0x5d, 0x5c, 0x24, 0x3b, 0x9, 0x13, 0x8, 0x23, 0x1c, 0x36, 0x38, 0x2b, 0x16,
	0x42, 0x61, 0x29, 0x27,
}

func arkCipher(c rune) rune {
	if c >= 0x61 && c <= 0x7a {
		return rune(arkXT[c-0x61])
	}
	if c >= 0x41 && c <= 0x5a {
		return rune(arkXT[c-0x27])
	}
	return c
}

// orderedObj:JSON object 保序键值(seed 键序进 transform 结果,不能进 Go map)
type orderedObj [][2]string

func arkTransformObj(o orderedObj) orderedObj {
	// 每 key 一条值;步骤直接在 val 上串行做(与 4 步分离等效,顺序一致)
	out := make(orderedObj, len(o))
	for i, kv := range o {
		s := kv[1]
		// 1) charcode+4(>0x7e 回绕 k-0x41)
		rs := []rune(s)
		for i2, c := range rs {
			k := c + 4
			if k > 0x7e {
				k -= 0x41
			}
			rs[i2] = k
		}
		// 2) digit→chr(0x21+d), letter→charcode 十进制串,其余原样
		var b2 strings.Builder
		for _, c := range rs {
			if c >= '0' && c <= '9' {
				b2.WriteByte(byte(c-'0') + 0x21)
			} else if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
				b2.WriteString(fmt.Sprint(int64(c)))
			} else {
				b2.WriteRune(c)
			}
		}
		// 3) XT ×3
		rs3 := []rune(b2.String())
		for rep := 0; rep < 3; rep++ {
			for i3, c := range rs3 {
				rs3[i3] = arkCipher(c)
			}
		}
		// 4) 半 swap
		v := string(rs3)
		K := len([]rune(v)) / 2
		r4 := []rune(v)
		out[i] = [2]string{kv[0], string(r4[K:]) + string(r4[:K])}
	}
	return out
}

// parseOrderedArr:JSON array → []orderedObj(元素是 object;非 object 元素走 {"":v})
func parseOrderedArr(raw string) ([]orderedObj, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return nil, fmt.Errorf("seed not array: %.80s", raw)
	}
	var arr []orderedObj
	for dec.More() {
		var obj orderedObj
		tt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if d, ok := tt.(json.Delim); ok && d == '{' {
			for dec.More() {
				kt, _ := dec.Token()
				key, _ := kt.(string)
				var vv json.RawMessage
				_ = dec.Decode(&vv)
				// String(v):JS 语义 —— 字符串取本体,数字/布尔/bool→toString,对象→JSON
				s := string(vv)
				if len(vv) > 0 && vv[0] == '"' {
					var sv string
					_ = json.Unmarshal(vv, &sv)
					s = sv
				} else if s == "null" {
					s = "null"
				}
				obj = append(obj, [2]string{key, s})
			}
			_, _ = dec.Token() // 吃掉 '}'
		} else {
			obj = append(obj, [2]string{"", fmt.Sprint(tt)})
		}
		arr = append(arr, obj)
	}
	_, _ = dec.Token() // ]
	return arr, nil
}

// arkTransformJSON:JSON.stringify(transform(seed)) —— seed 是 JSON 数组文本
func arkTransformJSON(seedJSON string) (string, error) {
	objs, err := parseOrderedArr(seedJSON)
	if err != nil {
		return "", err
	}
	t := make([]orderedObj, len(objs))
	for i, o := range objs {
		t[i] = arkTransformObj(o)
	}
	var b strings.Builder
	b.WriteByte('[')
	for i, o := range t {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('{')
		for k2, kv := range o {
			if k2 > 0 {
				b.WriteByte(',')
			}
			b.WriteString(jsQuote(kv[0]))
			b.WriteByte(':')
			b.WriteString(jsQuote(kv[1]))
		}
		b.WriteByte('}')
	}
	b.WriteByte(']')
	return b.String(), nil
}

// bruteSplit:单 split nonce 扫描,sha512(chunk+q)==target,q+1 = attempt_count
// 热路径零分配:单 hasher 复用 + 手写 itoa
func bruteSplit(ctx context.Context, chunk, target string, start int64, progress func(int64)) (int64, error) {
	tgt, err := hex.DecodeString(target)
	if err != nil {
		return 0, fmt.Errorf("bad target %q", target)
	}
	h := sha512.New()
	var sum [64]byte
	var nb [24]byte
	for q := start; ; q++ {
		if q&0xFFFF == 0 {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			default:
			}
		}
		n := itoa(nb[:], q)
		h.Reset()
		h.Write([]byte(chunk))
		h.Write(nb[:n])
		h.Sum(sum[:0])
		if hexEqual(sum[:], tgt) {
			return q + 1, nil
		}
		if progress != nil && q&0xFFFFF == 0xFFFFF {
			progress(q - start + 1)
		}
	}
}

func itoa(buf []byte, v int64) int {
	if v == 0 {
		buf[0] = '0'
		return 1
	}
	i := len(buf)
	neg := v < 0
	u := uint64(v)
	if neg {
		u = uint64(-v)
	}
	for u > 0 {
		i--
		buf[i] = byte('0' + u%10)
		u /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	copy(buf, buf[i:])
	return len(buf) - i
}

func hexEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// grindOne:单 split,strided 全核并行,任一命中即返 q+1
func (m *sherlockMint) grindOne(ctx context.Context, chunk, target string, start int64) (int64, error) {
	procs := runtime.GOMAXPROCS(0)
	if procs < 1 {
		procs = 1
	}
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	var iters atomic.Int64
	hit := make(chan int64, procs)
	t0 := time.Now()
	for w := 0; w < procs; w++ {
		go func(off int64) {
			ac, err := bruteStrided(ctx2, chunk, target, start+off, int64(procs), &iters)
			if err == nil {
				select {
				case hit <- ac:
				default:
				}
			}
		}(int64(w))
	}
	for {
		select {
		case ac := <-hit:
			return ac, nil
		case <-ctx2.Done():
			return 0, ctx2.Err()
		case <-time.After(110 * time.Second):
			return 0, fmt.Errorf("split timeout iters=%.1fM rate=%.2fM/s", float64(iters.Load())/1e6, float64(iters.Load())/time.Since(t0).Seconds()/1e6)
		}
	}
}

// grindSplits:所有 split × 跨度分片 全并行扫 nonce
// 单 split 内 stride 条 worker 轮流扫(start+w, +stride),命中即停
// 每个 split 独立从 start 起扫 —— 服务端预定的 q_i 天然递增,各扫各的不影响正确性
func (m *sherlockMint) grindSplits(ctx context.Context, chunks []string, targets []string, start int64, onHit func(i int, ac int64)) ([]int64, error) {
	return m.grindSplitsWant(ctx, chunks, targets, start, nil, onHit)
}

// grindSplitsWant:want[i]=false 的 split 不磨(report_splits 只要求报的)
func (m *sherlockMint) grindSplitsWant(ctx context.Context, chunks []string, targets []string, start int64, want []bool, onHit func(i int, ac int64)) ([]int64, error) {
	res := make([]int64, len(chunks))
	var rmu sync.Mutex
	errCh := make(chan error, 1)
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	procs := runtime.GOMAXPROCS(0)
	stride := procs
	if len(chunks) > 0 && stride > 12 {
		stride = 12 // 防 goroutine 爆炸,12×5=60 已远超核数
	}
	if stride < 1 {
		stride = 1
	}
	var iters atomic.Int64
	var wg sync.WaitGroup
	for i := range chunks {
		i := i
		if want != nil && !want[i] {
			continue
		}
		subCtx, subCancel := context.WithCancel(ctx2)
		defer subCancel()
		for w := 0; w < stride; w++ {
			w := int64(w)
			wg.Add(1)
			go func() {
				defer wg.Done()
				ac, err := bruteStrided(subCtx, chunks[i], targets[i], start+w, int64(stride), &iters)
				if err != nil {
					if ctxErr := subCtx.Err(); ctxErr != nil {
						return // 命中后被 cancel 的兄弟 worker,不是错
					}
					select {
					case errCh <- err:
						cancel()
					default:
					}
					return
				}
				rmu.Lock()
				res[i] = ac
				rmu.Unlock()
				subCancel() // 停掉本 split 其余 stride worker
				if onHit != nil {
					onHit(i, ac)
				}
			}()
		}
	}
	// 吞吐打点
	t0 := time.Now()
	done := make(chan struct{})
	go func() {
		tk := time.NewTicker(10 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-done:
				return
			case <-tk.C:
				n := iters.Load()
				el := time.Since(t0).Seconds()
				m.vlog(fmt.Sprintf("grind %.1fM iters (%.1fM/s)", float64(n)/1e6, float64(n)/el/1e6))
			}
		}
	}()
	waitDone := make(chan struct{})
	go func() { wg.Wait(); close(waitDone) }()
	select {
	case <-waitDone:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(100 * time.Second):
		// 实测 partial 在 65s 仍被受理(block)—— 死线 >75s,多磨一会儿
		return res, fmt.Errorf("grind timeout iters=%.1fM rate=%.2fM/s", float64(iters.Load())/1e6, float64(iters.Load())/time.Since(t0).Seconds()/1e6)
	}
	close(done)
	select {
	case err := <-errCh:
		return nil, err
	default:
	}
	return res, nil
}

// bruteStrided:q = start, start+stride, start+2*stride... 扫描;命中返回 q+1
// mid-state:chunk 的 hash 状态 MarshalBinary 快照 → 每 nonce UnmarshalBinary 恢复,
// 只压尾部 nonce+pad 块,不重压 chunk(2-5x)
func bruteStrided(ctx context.Context, chunk, target string, start, stride int64, cnt *atomic.Int64) (int64, error) {
	tgt, err := hex.DecodeString(target)
	if err != nil {
		return 0, fmt.Errorf("bad target %q", target)
	}
	// mid-state + AVX2 单块:chunk 的完整块预压一次,每 nonce 只压尾部 1-2 块
	cb := []byte(chunk)
	mid, tail, tl := sha512Mid(cb)
	var nb [24]byte
	var blk [256]byte
	var nonceOff, nbytes, curLen = 0, 0, -1
	var sum [64]byte
	var local int64
	for q := start; ; q += stride {
		local++
		if local&0xFFFFF == 0 {
			if cnt != nil {
				cnt.Add(local)
				local = 0
			}
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			default:
			}
		}
		n := itoa(nb[:], q)
		if n != curLen {
			blk, nbytes = tailBlocks(tail, tl, n)
			nonceOff = len(tail)
			curLen = n
		}
		sum = tailDigest(mid, &blk, nonceOff, nb[:n], nbytes)
		if hexEqual(sum[:], tgt) {
			if cnt != nil {
				cnt.Add(local)
			}
			return q + 1, nil
		}
	}
}

// runArkWorker:goja 里跑官方 sequence worker,btoa 拦截第一个长 latin1 输入
// = utf16le(JSON.stringify(transform(seed))) → 返回 (base64 输出即 h, utf16le 解码后的 JSON 文本)
// workType:work_config.work_type —— 服务端每轮可换 transform 变体,硬编码 1 会
// 使 round3+ 的 h 全错(磨不中)
func (m *sherlockMint) runArkWorker(src string, seedJSON string, workType string, timeout time.Duration) (string, string, error) {
	r := goja.New()
	r.SetMaxCallStackSize(1 << 20)
	var capturedB64 string
	var capturedLatin1 []byte
	var btoaCands [][]byte // 全部 btoa 输入(≥40B),最后选能解码成 JSON 的
	_ = r.Set("btoa", func(call goja.FunctionCall) goja.Value {
		s := call.Argument(0).String()
		// latin1 还原:JS string char code ≤255 → 逐 rune 取 byte(UTF-8 不能直接用)
		latin := make([]byte, 0, len(s))
		for _, ch := range s {
			latin = append(latin, byte(ch))
		}
		if len(s) > 40 {
			btoaCands = append(btoaCands, latin)
			if capturedB64 == "" && len(s) > 200 {
				capturedLatin1 = latin
				capturedB64 = base64.StdEncoding.EncodeToString(latin)
			}
		}
		return r.ToValue(base64.StdEncoding.EncodeToString(latin))
	})
	_ = r.Set("atob", func(call goja.FunctionCall) goja.Value {
		b, _ := base64.StdEncoding.DecodeString(call.Argument(0).String())
		return r.ToValue(string(b))
	})
	_ = r.Set("postMessage", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	var msgHandler goja.Callable
	_ = r.Set("addEventListener", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) > 1 && call.Argument(0).String() == "message" {
			if fn, ok := goja.AssertFunction(call.Argument(1)); ok {
				msgHandler = fn
			}
		}
		return goja.Undefined()
	})
	_ = r.Set("removeEventListener", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	var pendingTimers []func()
	_ = r.Set("setTimeout", func(call goja.FunctionCall) goja.Value {
		if fn, ok := goja.AssertFunction(call.Argument(0)); ok {
			pendingTimers = append(pendingTimers, func() { _, _ = fn(goja.Undefined()) })
		}
		return r.ToValue(len(pendingTimers))
	})
	_ = r.Set("clearTimeout", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("setInterval", func(call goja.FunctionCall) goja.Value {
		if fn, ok := goja.AssertFunction(call.Argument(0)); ok {
			pendingTimers = append(pendingTimers, func() { _, _ = fn(goja.Undefined()) })
		}
		return r.ToValue(len(pendingTimers))
	})
	_ = r.Set("clearInterval", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("queueMicrotask", func(call goja.FunctionCall) goja.Value {
		if fn, ok := goja.AssertFunction(call.Argument(0)); ok {
			pendingTimers = append(pendingTimers, func() { _, _ = fn(goja.Undefined()) })
		}
		return goja.Undefined()
	})
	_ = r.Set("importScripts", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("performance", map[string]any{"now": func() float64 { return float64(time.Now().UnixMilli()) }})
	_ = r.Set("crypto", map[string]any{
		"getRandomValues": func(call goja.FunctionCall) goja.Value {
			fillRandomTypedArray(call.Argument(0).ToObject(r))
			return call.Argument(0)
		},
		"randomUUID": func(call goja.FunctionCall) goja.Value {
			return r.ToValue(randomUUIDString())
		},
		// round3+ 的 transform/grind 走 WebCrypto —— VM 线程内同步算,立即 resolve
		"subtle": map[string]any{
			"digest": func(call goja.FunctionCall) goja.Value {
				p, res, rej := r.NewPromise()
				algo := call.Argument(0)
				name := ""
				if o := algo.ToObject(r); o != nil && o.Get("name") != nil {
					name = o.Get("name").String()
				} else {
					name = algo.String()
				}
				// Uint8Array/ArrayBuffer → bytes
				_ = r.Set("__dig", call.Argument(1))
				bufv, e := r.RunString(`(function(){const d=__dig;const u=(d instanceof ArrayBuffer)?new Uint8Array(d):new Uint8Array(d.buffer||d,d.byteOffset||0,d.byteLength);let s='';for(let i=0;i<u.length;i++)s+=String.fromCharCode(u[i]);return s;})()`)
				if e != nil {
					rej(r.ToValue("digest arg"))
					return r.ToValue(p)
				}
				// latin1 语义:String.fromCharCode 的每个码元=1 字节,必须 rune→byte
				// ([]byte(string) 会把 ≥128 字节弄成 UTF-8 双字节 → 输入腐蚀)
				sv := bufv.String()
				inb := make([]byte, 0, len(sv))
				for _, ch := range sv {
					inb = append(inb, byte(ch))
				}
				var out []byte
				switch name {
				case "SHA-512", "SHA512", "sha512", "sha-512":
					s := sha512.Sum512(inb)
					out = s[:]
				case "SHA-256", "SHA256", "sha256", "sha-256":
					s := sha256.Sum256(inb)
					out = s[:]
				case "SHA-1", "SHA1", "sha1", "sha-1":
					s := sha1.Sum(inb)
					out = s[:]
				default:
					rej(r.ToValue("unsupported algo " + name))
					return r.ToValue(p)
				}
				var sb strings.Builder
				for i, x := range out {
					if i > 0 {
						sb.WriteByte(',')
					}
					sb.WriteString(fmt.Sprint(x))
				}
				ab, e2 := r.RunString(`new Uint8Array([` + sb.String() + `]).buffer`)
				if e2 != nil {
					rej(r.ToValue("ab"))
					return r.ToValue(p)
				}
				res(ab)
				return r.ToValue(p)
			},
		},
	})
	_ = r.Set("Worker", func(goja.FunctionCall) goja.Value {
		o := r.NewObject()
		_ = o.Set("postMessage", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
		_ = o.Set("terminate", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
		return o
	})
	self := r.GlobalObject()
	_ = r.Set("self", self)
	var postedObj goja.Value
	_ = self.Set("postMessage", func(call goja.FunctionCall) goja.Value {
		postedObj = call.Argument(0)
		return goja.Undefined()
	})
	timer := time.AfterFunc(timeout, func() { r.Interrupt("worker timeout") })
	_, _ = r.RunString(`globalThis.TextEncoder=class{encode(s){const b=unescape(encodeURIComponent(s));const u=new Uint8Array(b.length);for(let i=0;i<b.length;i++)u[i]=b.charCodeAt(i);return u;}encodeInto(s,d){const u=this.encode(s);const n=Math.min(u.length,d.length);d.set(u.subarray(0,n));return{read:s.length,written:n};}};
globalThis.TextDecoder=class{decode(u){if(u==null)return'';const b=u instanceof Uint8Array?u:new Uint8Array(u);let s='';for(const c of b)s+=String.fromCharCode(c);try{return decodeURIComponent(escape(s));}catch(_){return s;}}};`)
	if _, err := r.RunString(src); err != nil {
		timer.Stop()
		return "", "", fmt.Errorf("worker eval: %w", err)
	}
	// wm 走 JSON 文本(seed 原始 JSON 保持键序,不进 Go map)
	wmJ := `{"type":"start","data":{"type":` + workType + `,"itimeout":1000,"startingNonce":0,"targetHashData":[{"targetHashData":"` + strings.Repeat("0", 128) + `"}],"seed":` + seedJSON + `}}`
	// handler 获取顺序:addEventListener 捕获 > 全局 onmessage > self.onmessage
	if msgHandler != nil {
		if _, err := r.RunString(fmt.Sprintf(`var __ev={data:%s}`, wmJ)); err == nil {
			_, _ = msgHandler(goja.Undefined(), r.Get("__ev"))
		} else {
			m.vlog("wmJ parse err: " + err.Error())
		}
	} else if _, err := r.RunString(fmt.Sprintf(`(typeof onmessage==='function'?onmessage({data:%s}):self.onmessage&&self.onmessage({data:%s}))`, wmJ, wmJ)); err != nil {
		m.vlog("onmsg err: " + err.Error())
	}
	m.vlog(fmt.Sprintf("worker src=%dB handler=%v onmsgT=%s timers=%d", len(src), msgHandler != nil, r.Get("onmessage").ExportType(), len(pendingTimers)))
	defer func() {
		if capturedB64 == "" && postedObj != nil {
			_ = r.Set("__p", postedObj)
			if v, e := r.RunString(`JSON.stringify(__p)`); e == nil {
				s := v.String()
				if len(s) > 600 {
					s = s[:600]
				}
				m.vlog("worker posted: " + s)
			}
		}
	}()
	// microtask + pending timers 收尾(transform 可能在 setTimeout 里)
	for n := 0; n < 200 && capturedB64 == ""; n++ {
		_, _ = r.RunString(`void 0`)
		if len(pendingTimers) == 0 {
			break
		}
		fn := pendingTimers[0]
		pendingTimers = pendingTimers[1:]
		fn()
	}
	timer.Stop()
	// 从全部 btoa 候选里选能解码成 JSON 的 —— utf16le 或 latin1 都试
	decodeJSON := func(b []byte) (string, bool) {
		// utf16le
		if len(b) >= 2 && len(b)%2 == 0 {
			u16 := make([]uint16, len(b)/2)
			for i := range u16 {
				u16[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
			}
			s := string(utf16.Decode(u16))
			if json.Valid([]byte(s)) {
				return s, true
			}
		}
		// latin1
		s := string(b)
		if json.Valid([]byte(s)) {
			return s, true
		}
		return "", false
	}
	var jText string
	// 首选:当前捕获的能 decode 成 JSON
	if capturedLatin1 != nil {
		if s, ok := decodeJSON(capturedLatin1); ok {
			jText = s
		}
	}
	if jText == "" {
		// 从候选里找第一个能 decode 的(跳过误捕的非 JSON btoa)
		for _, cand := range btoaCands {
			if s, ok := decodeJSON(cand); ok {
				jText = s
				capturedLatin1 = cand
				capturedB64 = base64.StdEncoding.EncodeToString(cand)
				break
			}
		}
	}
	if capturedLatin1 == nil || jText == "" {
		return "", "", fmt.Errorf("btoa capture empty (cands=%d)", len(btoaCands))
	}
	// capturedB64 = base64(utf16le(JSON.stringify)) = h —— 与 worker/浏览器完全一致
	return capturedB64, jText, nil
}

// workerGrind:官方 worker 自磨验证 —— wm 带真 targets + startingNonce,
// 等 postMessage 结果(debug:若 worker 能中而 Go 磨不中 → h/语义错;都中不了 → 难度问题)
func (m *sherlockMint) workerGrind(src, seedJSON string, workType string, targets []string, start int64, timeout time.Duration) {
	r := goja.New()
	r.SetMaxCallStackSize(1 << 20)
	var posted goja.Value
	self := r.GlobalObject()
	_ = r.Set("self", self)
	_ = r.Set("btoa", func(call goja.FunctionCall) goja.Value {
		s := call.Argument(0).String()
		latin := make([]byte, 0, len(s))
		for _, ch := range s {
			latin = append(latin, byte(ch))
		}
		return r.ToValue(base64.StdEncoding.EncodeToString(latin))
	})
	_ = r.Set("setTimeout", func(call goja.FunctionCall) goja.Value {
		if fn, ok := goja.AssertFunction(call.Argument(0)); ok {
			go func() { time.Sleep(30 * time.Millisecond); _, _ = fn(goja.Undefined()) }()
		}
		return r.ToValue(1)
	})
	_ = r.Set("clearTimeout", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("setInterval", func(goja.FunctionCall) goja.Value { return r.ToValue(1) })
	_ = r.Set("clearInterval", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("queueMicrotask", func(call goja.FunctionCall) goja.Value {
		if fn, ok := goja.AssertFunction(call.Argument(0)); ok {
			_, _ = fn(goja.Undefined())
		}
		return goja.Undefined()
	})
	_ = r.Set("performance", map[string]any{"now": func() float64 { return float64(time.Now().UnixMilli()) }})
	_ = r.Set("crypto", map[string]any{"getRandomValues": func(call goja.FunctionCall) goja.Value {
		fillRandomTypedArray(call.Argument(0).ToObject(r))
		return call.Argument(0)
	}, "subtle": map[string]any{
		"digest": func(call goja.FunctionCall) goja.Value {
			p, res, rej := r.NewPromise()
			_ = r.Set("__dig", call.Argument(1))
			bufv, e := r.RunString(`(function(){const d=__dig;const u=(d instanceof ArrayBuffer)?new Uint8Array(d):new Uint8Array(d.buffer||d,d.byteOffset||0,d.byteLength);let s='';for(let i=0;i<u.length;i++)s+=String.fromCharCode(u[i]);return s;})()`)
			if e != nil {
				rej(r.ToValue("digest arg"))
				return r.ToValue(p)
			}
			sv := bufv.String()
			inb := make([]byte, 0, len(sv))
			for _, ch := range sv {
				inb = append(inb, byte(ch))
			}
			sum := sha512.Sum512(inb)
			var sb strings.Builder
			for i, x := range sum {
				if i > 0 {
					sb.WriteByte(',')
				}
				sb.WriteString(fmt.Sprint(x))
			}
			ab, e2 := r.RunString(`new Uint8Array([` + sb.String() + `]).buffer`)
			if e2 != nil {
				rej(r.ToValue("ab"))
				return r.ToValue(p)
			}
			res(ab)
			return r.ToValue(p)
		},
	}})
	_ = self.Set("postMessage", func(call goja.FunctionCall) goja.Value {
		posted = call.Argument(0)
		return goja.Undefined()
	})
	thd := ""
	for i, t := range targets {
		if i > 0 {
			thd += ","
		}
		thd += `{"target":` + jsStr(t) + `}`
	}
	wmJ := `{"type":"start","data":{"type":` + workType + `,"itimeout":20000,"startingNonce":` + fmt.Sprint(start) + `,"targetHashData":[` + thd + `],"seed":` + seedJSON + `}}`
	_, _ = r.RunString(`globalThis.TextEncoder=class{encode(s){const b=unescape(encodeURIComponent(s));const u=new Uint8Array(b.length);for(let i=0;i<b.length;i++)u[i]=b.charCodeAt(i);return u;}encodeInto(s,d){const u=this.encode(s);const n=Math.min(u.length,d.length);d.set(u.subarray(0,n));return{read:s.length,written:n};}};
globalThis.TextDecoder=class{decode(u){if(u==null)return'';const b=u instanceof Uint8Array?u:new Uint8Array(u);let s='';for(const c of b)s+=String.fromCharCode(c);try{return decodeURIComponent(escape(s));}catch(_){return s;}}};`)
	if _, err := r.RunString(src); err != nil {
		m.vlog("workerGrind eval: " + err.Error())
		return
	}
	if _, err := r.RunString(`self.onmessage({data:` + wmJ + `})`); err != nil {
		m.vlog("workerGrind onmsg: " + err.Error())
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if posted != nil {
			_ = r.Set("__p", posted)
			if v, e := r.RunString(`JSON.stringify(__p)`); e == nil {
				s := v.String()
				if len(s) > 400 {
					s = s[:400]
				}
				m.vlog("workerGrind posted: " + s)
			}
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	m.vlog("workerGrind no result in " + timeout.String())
}

// jsStr:把 Go string 转成安全内嵌的 JS 字符串字面量
func jsStr(s string) string {
	b, _ := json.Marshal(s) // Go marshal 的转义恰好是合法 JS 字符串
	return string(b)
}

// jsQuote:JSON.stringify 风格的字符串转义 —— 只转 "\、控制字符,<>& 不转
func jsQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range s {
		switch {
		case c == '"':
			b.WriteString(`\"`)
		case c == '\\':
			b.WriteString(`\\`)
		case c < 0x20:
			switch c {
			case '\b':
				b.WriteString(`\b`)
			case '\f':
				b.WriteString(`\f`)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			default:
				b.WriteString(fmt.Sprintf(`\u%04x`, c))
			}
		default:
			b.WriteRune(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// solveArkPows:对 sid 会话执行完整 pows 链。
// 返回 action:'challenge'(进入图像)|'done'(会话已通过)|'error'
func (m *sherlockMint) solveArkPows(ctx context.Context, sid string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		act, err := m.solveArkPowsOnce(ctx, sid)
		if err == nil {
			return act, nil
		}
		lastErr = err
		m.vlog(fmt.Sprintf("pows attempt%d err=%v — 重 setup 抽新题", attempt, err))
		// block 的 session 基本是定死的 —— 重试 1 次就够,剩下交给
		// take-over 换全新 session 重抽
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return "", lastErr
}

func (m *sherlockMint) solveArkPowsOnce(ctx context.Context, sid string) (string, error) {
	st, raw, err := m.arkReq("GET", arkHost+"/pows/setup?session_token="+url.QueryEscape(sid), map[string]string{"referer": arkEnfRef}, "")
	if err != nil {
		return "", err
	}
	if st != 200 {
		// game 类型的 session pows/setup 直接 400 —— 它要的是图像挑战不是 pows,
		// 返回 sentinel 让调用方直接走 gfct 路线,别白重试
		if strings.Contains(string(raw), "Invalid Request") {
			return "game", nil
		}
		return "", fmt.Errorf("pows/setup %d: %.200s", st, raw)
	}
	var setup powSetup
	if err := json.Unmarshal(raw, &setup); err != nil || setup.PowToken == "" {
		return "", fmt.Errorf("pows/setup bad err=%v: %.300s", err, raw)
	}
	// splits 字段兜底:target_hash / targetHash / target 任选
	var rawCfg map[string]json.RawMessage
	_ = json.Unmarshal(raw, &rawCfg)
	if os.Getenv("ARK_POW_DEBUG") != "" {
		_ = os.WriteFile("ark_wc.json", raw, 0644)
	}
	m.vlog(fmt.Sprintf("pows wc=%.900s", rawCfg["work_config"]))
	if wc, ok := rawCfg["work_config"]; ok {
		var wcj map[string]json.RawMessage
		_ = json.Unmarshal(wc, &wcj)
		for _, k := range []string{"splits", "split"} {
			if sp, ok := wcj[k]; ok {
				var arr []map[string]json.RawMessage
				if json.Unmarshal(sp, &arr) == nil && len(arr) > 0 && len(setup.WorkConfig.Splits) == 0 {
					for _, s := range arr {
						var th string
						for _, fk := range []string{"target_hash", "targetHash", "target", "hash"} {
							if v, ok := s[fk]; ok {
								_ = json.Unmarshal(v, &th)
								if th != "" {
									break
								}
							}
						}
						setup.WorkConfig.Splits = append(setup.WorkConfig.Splits, struct {
							TargetHash string `json:"target_hash"`
						}{TargetHash: th})
					}
				}
			}
		}
		m.vlog(fmt.Sprintf("pows wc keys=%v", func() (ks []string) {
			for k := range wcj {
				ks = append(ks, k)
			}
			return
		}()))
	}
	m.vlog(fmt.Sprintf("pows setup splits=%d timeout=%v type=%v wc=%.500s", len(setup.WorkConfig.Splits), setup.Timeout, setup.WorkType, raw))
	_ = os.WriteFile("pows_setup.json", raw, 0644)
	powToken := setup.PowToken
	workCfg := setup.WorkConfig
	workType := fmt.Sprint(setup.WorkType)
	if len(workType) == 0 || len(workType) > 8 {
		workType = "1"
	}
	for _, c := range workType {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_') {
			workType = "1"
			break
		}
	}
	arkSeqSrc := ""
	// 真 Edge:pow frame(setup.url)发 setup/started/split,enforcement frame 发 check
	powRef := setup.URL
	if powRef == "" {
		powRef = arkEnfRef
	}

	for round := 0; round < 8; round++ {
		_, _, _ = m.arkReq("POST", arkHost+"/pows/started", map[string]string{
			"content-type": "application/json", "origin": arkHost, "referer": powRef,
		}, jsonStr(map[string]any{"session_token": sid, "pow_token": powToken, "round": round, "time": time.Now().UnixMilli()}))

		// 阶段 A:j = transform(seed) —— 官方 sequence worker(goja 跑,btoa 截获)
		// worker 的 transform 与 powsolver 简化版不同 —— 必须用官方 JS
		seedTxt := string(workCfg.Seed)
		if strings.TrimSpace(seedTxt) == "" {
			return "", fmt.Errorf("work_config.seed empty")
		}
		if arkSeqSrc == "" {
			if stx, sraw, e := m.arkReq("GET", setup.Sequence, map[string]string{"referer": powRef}, ""); e == nil && stx == 200 {
				arkSeqSrc = string(sraw)
				_ = os.WriteFile("arkseq.js", sraw, 0644)
			} else {
				return "", fmt.Errorf("sequence %d", stx)
			}
		}
		h, jText, err := m.runArkWorker(arkSeqSrc, seedTxt, workType, 15*time.Second)
		if err != nil {
			return "", fmt.Errorf("worker j: %w", err)
		}
		chunks := splitChunks(h, len(workCfg.Splits))
		targets := make([]string, len(workCfg.Splits))
		for i := range workCfg.Splits {
			targets[i] = workCfg.Splits[i].TargetHash
			if targets[i] == "" {
				return "", fmt.Errorf("split%d empty target (work_config=%.300s)", i, raw)
			}
		}
		start := workCfg.StartingNonce
		nonce := start
		m.vlog(fmt.Sprintf("pow round%d chunks=%d start=%d hlen=%d j=%.80s", round, len(chunks), nonce, len(h), jText))

		// 阶段 B:全部 split 并行磨 —— 服务端预定的 q_i 本来就递增,各自独立从 start 扫
		// 总耗时 = max(split) 而非 sum —— 5x 有效提速,挤进 75s/round 预算
		ts := time.Now()
		var splitSeen sync.Map
		var hitAt map[int]int64
		hitAt = make(map[int]int64)
		postSplit := func(i int, ac int64) {
			splitSeen.Store(i, true)
			hitAt[i] = ac
			m.vlog(fmt.Sprintf("  split%d ac=%d %dms", i, ac, time.Since(ts).Milliseconds()))
			ms := time.Since(ts).Milliseconds()
			if ms < 1 {
				ms = 1
			}
			// per-split 速率 = 该 split 扫过的 nonce 数 / 用时 —— 与 check 的口径一致
			hr := float64(ac-start) / float64(ms)
			if hr < 1 || hr > 30 {
				hr = 7.0 + float64(randInt(0, 600))/100.0
			}
			_, _, _ = m.arkReq("POST", arkHost+"/pows/split", map[string]string{
				"content-type": "application/json", "origin": arkHost, "referer": powRef,
			}, jsonStr(map[string]any{
				"session_token": sid, "pow_token": powToken, "round": round, "time": time.Now().UnixMilli(),
				"split_num": i, "execution_time": ms,
				"hash_rate": hr, "result": ac,
			}))
		}
		// 串行链式磨 —— 与浏览器 worker 语义一致:q_{i} 从 q_{i-1} 命中点起扫,
		// 结果天然 q_{i+1}>q_i。
		// 节奏伪装:浏览器 worker 慢得多,split 上报和 check 都放慢到人类档,
		// 秒级完成是明显的自动化信号(服务端可能据此 escalate 难度)
		grCtx, grCancel := context.WithTimeout(ctx, 62*time.Second)
		nonce2 := start
		results := make([]int64, len(chunks))
		got := make([]bool, len(chunks))
		var gerr error
		var leadingNonce string
		var leadingIters int64
		if len(targets) < len(chunks) {
			// type=0 变体:work_config 无 splits —— 按 chunk 数生成占位 target
			// (leading 序列的 check 只看 transform/结果,目标校验在 worker 内)
			for len(targets) < len(chunks) {
				targets = append(targets, "")
			}
		}
		if len(workCfg.Splits) == 0 {
			// type=0 leading 变体:sha512(seedStr+nonce) 前 count 个 hex 零。
			// worker 语义:nonce = Math.random().toString(36).slice(2,15)
			count := workCfg.Count
			if count <= 0 {
				count = 5
			}
			m.vlog(fmt.Sprintf("pow type=0 leading grind count=%d", count))
			// worker 实锤:d() 里 a = J(JSON.stringify(原始seed)) = b64(utf16le(seedTxt))
			// hash 输入 = a + nonce —— 不是 transform!
			// 只能用 b64 公式 —— 原文 seedTxt 命中纯属运气,服务端校验不过就 block
			hLead := utf16Base64Str(seedTxt)
			nonce, iters, lerr := m.grindLeadingMulti(grCtx, []string{hLead}, count)
			if lerr != nil {
				gerr = lerr
			} else {
				leadingNonce = nonce
				leadingIters = iters
				m.vlog(fmt.Sprintf("  leading hit nonce=%s iters=%d", nonce, iters))
			}
			chunks = nil
			results = nil
			got = nil
		}
		// 真 Edge 只上报 work_config.report_splits 列出的 split(实测只发 split_num=1)
		reportSet := map[int]bool{}
		for _, rs := range workCfg.ReportSplits {
			reportSet[rs] = true
		}
		if len(reportSet) == 0 {
			for i := range results {
				reportSet[i] = true
			}
		}
		// 真 Edge:5 个 worker 并行磨,每个 split 一出结果立刻 post(实测 split 随磨随报)
		splitReported := sync.Map{}
		onHit := func(i int, ac int64) {
			results[i] = ac
			got[i] = true
			splitSeen.Store(i, true)
			if reportSet[i] {
				if _, dup := splitReported.LoadOrStore(i, true); !dup {
					postSplit(i, ac)
				}
			}
		}
		want := make([]bool, len(chunks))
		for i := range want {
			want[i] = true
		}
		if _, e := m.grindSplitsWant(grCtx, chunks, targets, start, want, onHit); e != nil {
			gerr = e
			m.vlog(fmt.Sprintf("  splits err %v", e))
		}
		grCancel()
		_ = nonce2
		// exec 是自报值,真实墙钟无所谓 —— 不额外等,直接进 transform/check
		if gerr != nil {
			// 浏览器 worker 超时也会把已有结果 POST —— 服务端可能回 challenge/next
			// 照实提交 partial,别空跑
			m.vlog(fmt.Sprintf("grind partial err=%v found=%v", gerr, got))
			if results == nil {
				return "", fmt.Errorf("grind: %w", gerr)
			}
		}
		execMs := time.Since(ts).Milliseconds()
		if execMs < 1 {
			execMs = 1
		}
		m.vlog(fmt.Sprintf("pow round%d grind %dms", round, execMs))

		// 阶段 C:finalTransform = transform([...j, z])
		var seedB string
		var zParts []string
		for i, ac := range results {
			if got[i] {
				// 真浏览器 z 对象的 attempt_count 是字符串(Edge 实测 {"0":"32038"})
				zParts = append(zParts, fmt.Sprintf(`"%d":"%d"`, i, ac))
			}
		}
		zJson := "{" + strings.Join(zParts, ",") + "}"
		if len(workCfg.Splits) == 0 && leadingNonce != "" {
			// type=0:worker 追加 {[nonce]:nonce}(自键自值)
			zb, _ := json.Marshal(leadingNonce)
			zJson = "{" + string(zb) + ":" + string(zb) + "}"
		}
		baseArr := jText
		if len(workCfg.Splits) == 0 {
			// leading:worker 把 nonce 对象追加进原始 seed 数组再 transform
			baseArr = seedTxt
		}
		if strings.HasPrefix(baseArr, "[") && strings.HasSuffix(baseArr, "]") {
			inner := strings.TrimSpace(baseArr[1 : len(baseArr)-1])
			if inner == "" {
				seedB = "[" + zJson + "]"
			} else {
				seedB = "[" + inner + "," + zJson + "]"
			}
		} else {
			seedB = "[" + baseArr + "," + zJson + "]"
		}
		_, finText, err := m.runArkWorker(arkSeqSrc, seedB, workType, 15*time.Second)
		if err != nil {
			return "", fmt.Errorf("worker final: %w", err)
		}
		var totalIters int64
		for i, ac := range results {
			if got[i] {
				totalIters += ac - start
			}
		}
		if totalIters < 1 {
			totalIters = 1
		}
		// execution_time 从目标速率反推 —— 真 Edge ~4-14 KH/s,
		// 声明的 iters/exec 恒等于 hash_rate,反推校验一致
		rateTarget := 5.0 + float64(randInt(0, 900))/100.0 // 5-14 KH/s
		execDecl := int64(float64(totalIters) / rateTarget)
		if to, _ := setup.Timeout.(float64); to > 0 && execDecl > int64(to)-3000 {
			execDecl = int64(to) - 3000
		}
		if execDecl < 2000 {
			execDecl = 2000
		}
		result := []any{}
		for i, ac := range results {
			if got[i] {
				result = append(result, map[string]any{"target_hash": targets[i], "attempt_count": ac})
			}
		}
		// hash_rate 必须和 iters/exec 自洽 —— 服务端会拿 attempt_count/execution_time
		// 反推速率,随机值和 nonce 数对不上就 escalate/block。真 Edge:7.605427…(实测值)
		hrDecl := float64(totalIters) / float64(execDecl) // iters/ms = KH/s ≈ rateTarget
		if hrDecl < 1 || hrDecl > 30 {
			hrDecl = 7.5 + float64(randInt(0, 500))/100.0
		}
		checkBody := map[string]any{
			"pow_token": powToken, "session_token": sid,
			"hash_rate":      hrDecl,
			"execution_time": execDecl,
			"transform":      json.RawMessage(finText),
			"result":         result,
		}
		if len(workCfg.Splits) == 0 && leadingNonce != "" {
			// type=0 leading:_pow_main.js Ke() 实锤 → result={result:nonce,iteration_count:iters}
			checkBody["result"] = map[string]any{
				"result":          leadingNonce,
				"iteration_count": leadingIters,
			}
		}
		// 官方 worker 超时会 post {message:'work_timeout'} —— api.js 照传,
		// 服务端可能据此转 challenge 而不是 block
		if gerr != nil {
			checkBody["message"] = "work_timeout"
		}
		// finText 可能不是合法 JSON(control chars / 解码残留)—— 兜底按字符串发
		if !json.Valid([]byte(finText)) {
			m.vlog(fmt.Sprintf("finText not json (%dB): %.120s", len(finText), finText))
			checkBody["transform"] = finText
		}
		cb, cberr := json.Marshal(checkBody)
		if cberr != nil {
			m.vlog("check marshal err: " + cberr.Error())
			cb = []byte("{}")
		}
		m.vlog(fmt.Sprintf("check body=%.400s", cb))
		if os.Getenv("ARK_POW_DEBUG") != "" {
			_ = os.WriteFile(fmt.Sprintf("ark_checkbody%d.json", round), cb, 0644)
		}
		cs, craw, err := m.arkReq("POST", arkHost+"/pows/check", map[string]string{
			// 真 Edge check: enforcement frame → text/plain + enforcement referer
			"content-type": "text/plain;charset=UTF-8", "origin": arkHost, "referer": arkEnfRef,
		}, string(cb))
		if err != nil {
			return "", err
		}
		// type=0 leading:body 结构未知 —— 同会话多格式轮换直到对(300s 窗口)
		if cs == 400 && len(workCfg.Splits) == 0 && leadingNonce != "" {
			base := map[string]any{
				"pow_token": powToken, "session_token": sid, "hash_rate": checkBody["hash_rate"],
				"execution_time": execDecl, "transform": json.RawMessage(finText),
				"round": round, "time": time.Now().UnixMilli(),
			}
			variants := []map[string]any{
				// _pow_main.js Ye():type=0 → result={result:nonce,iteration_count:iters}
				{"result": map[string]any{"result": leadingNonce, "iteration_count": leadingIters}},
				{"nonce": leadingNonce, "iterations": leadingIters},
				{"result": leadingNonce},
				{"result": []any{leadingNonce}},
			}
			for vi, v := range variants {
				merged := map[string]any{}
				for k, vv := range base {
					merged[k] = vv
				}
				for k, vv := range v {
					merged[k] = vv
				}
				vb, _ := json.Marshal(merged)
				m.vlog(fmt.Sprintf("check variant%d %.300s", vi, vb))
				vs, vraw, verr := m.arkReq("POST", arkHost+"/pows/check", map[string]string{
					"content-type": "text/plain;charset=UTF-8", "origin": arkHost, "referer": arkEnfRef,
				}, string(vb))
				if verr == nil && vs == 200 {
					m.vlog(fmt.Sprintf("check variant%d OK %.200s", vi, vraw))
					cs, craw = vs, vraw
					break
				}
				m.vlog(fmt.Sprintf("check variant%d %d %.120s", vi, vs, vraw))
			}
		}
		if os.Getenv("ARK_POW_DEBUG") != "" {
			_ = os.WriteFile(fmt.Sprintf("ark_check%d.json", round), craw, 0644)
		}
		var ck map[string]any
		_ = json.Unmarshal(craw, &ck)
		action, _ := ck["action"].(string)
		ckKeys := make([]string, 0, len(ck))
		for k := range ck {
			ckKeys = append(ckKeys, k)
		}
		m.vlog(fmt.Sprintf("pows/check %d action=%s keys=%v %.150s", cs, action, ckKeys, craw))
		switch {
		case action == "challenge":
			return "challenge", nil
		case action == "done" || action == "pass" || ck["token"] != nil:
			return "done", nil
		case action == "next" || action == "NEXT":
			if pt, _ := ck["pow_token"].(string); pt != "" {
				powToken = pt
			}
			if wt := ck["work_type"]; wt != nil {
				if wts := fmt.Sprint(wt); len(wts) <= 8 && wts != "" {
					workType = wts
					m.vlog(fmt.Sprintf("pow next work_type=%v", wt))
				}
			}
			if seq, _ := ck["sequence"].(string); seq != "" && seq != setup.Sequence {
				if st3, b, e := m.arkReq("GET", seq, map[string]string{"referer": arkEnfRef}, ""); e == nil && st3 == 200 {
					arkSeqSrc = string(b)
					m.vlog(fmt.Sprintf("pow round%d seq refresh %dB", round+1, len(b)))
				}
			}
			if wc, ok2 := ck["work_config"].(map[string]any); ok2 {
				if rb, _ := json.Marshal(wc); rb != nil {
					var cfg struct {
						Seed          json.RawMessage `json:"seed"`
						StartingNonce int64           `json:"starting_nonce"`
						ReportSplits  []int           `json:"report_splits"`
						Splits        []struct {
							TargetHash string `json:"target_hash"`
						} `json:"splits"`
					}
					if json.Unmarshal(rb, &cfg) == nil {
						workCfg.Seed = cfg.Seed
						workCfg.StartingNonce = cfg.StartingNonce
						workCfg.Splits = cfg.Splits
						workCfg.ReportSplits = cfg.ReportSplits
					}
				}
			}
			continue
		default:
			return "", fmt.Errorf("pows/check %d %s", cs, craw)
		}
	}
	return "done", nil
}

func jsonStr(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// grindLeadingMulti:type=0 leading pow —— 多种 seed 输入候选并行磨,
// 第一个命中的 nonce 即胜(JS 数组强转 vs JSON.stringify 不确定服务端校验哪种)
func (m *sherlockMint) grindLeadingMulti(ctx context.Context, seedCands []string, count int) (string, int64, error) {
	if count > 9 {
		count = 9 // 10+ 前导零不可行
	}
	procs := runtime.GOMAXPROCS(0)
	if procs < 1 {
		procs = 1
	}
	type hit struct {
		nonce string
		iters int64
	}
	hitCh := make(chan hit, procs)
	var itersTotal atomic.Int64
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	b36 := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	for w := 0; w < procs; w++ {
		go func(off int) {
			var it int64
			var rng uint64 = 0x9e3779b97f4a7c15*uint64(off+1) | 1
			for {
				select {
				case <-ctx2.Done():
					return
				default:
				}
				// 13 字符 base36 nonce(worker 用 Math.random 而不是单调自增)。
				// 本地 xorshift PRNG —— 不踩 atomic,~M/s 级
				nb := make([]byte, 13)
				for i := range nb {
					rng ^= rng << 13
					rng ^= rng >> 7
					rng ^= rng << 17
					nb[i] = b36[rng%36]
				}
				nonce := string(nb)
				it++
				itersTotal.Add(1)
				for _, sc := range seedCands {
					sum := sha512.Sum512([]byte(sc + nonce))
					if hexHasLeadingZeros(sum, count) {
						select {
						case hitCh <- hit{nonce, it}:
						default:
						}
						return
					}
				}
			}
		}(w)
	}
	select {
	case h := <-hitCh:
		return h.nonce, h.iters, nil
	case <-ctx2.Done():
		return "", itersTotal.Load(), ctx2.Err()
	case <-time.After(110 * time.Second):
		return "", itersTotal.Load(), fmt.Errorf("leading timeout iters=%.1fM", float64(itersTotal.Load())/1e6)
	}
}

var randCounter atomic.Int64

func mrand63() int64             { return randCounter.Add(1) * 6364136223846793005 }
func hexStr(sum [64]byte) string { return hex.EncodeToString(sum[:]) }
func hexHasLeadingZeros(sum [64]byte, n int) bool {
	// count 个前导零 hex digit —— 用字节前缀比较比 hex 字符串快
	fullBytes := n / 2
	for i := 0; i < fullBytes; i++ {
		if sum[i] != 0 {
			return false
		}
	}
	if n%2 == 1 {
		return sum[fullBytes]>>4 == 0
	}
	return true
}
