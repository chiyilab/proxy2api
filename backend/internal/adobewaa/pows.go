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
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/cyi-cc/vivid2api/backend/internal/waa/goja"
)

const arkEnfRef = "https://arks-client.adobe.com/v2/4.6.0/enforcement.45976ef6ebc5b29f650dc7ffed669d04.html"

type powSetup struct {
	PowToken   string `json:"pow_token"`
	Sequence   string `json:"sequence"`
	WorkType   string `json:"work_type"`
	Timeout    int    `json:"timeout"`
	WorkConfig struct {
		Seed          json.RawMessage `json:"seed"`
		StartingNonce int64           `json:"starting_nonce"`
		Splits        []struct {
			TargetHash string `json:"target_hash"`
		} `json:"splits"`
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
	resp, err := m.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, nil
}

// utf16Base64:Buffer.from(JSON.stringify(v),'utf16le').toString('base64') 同构
func utf16Base64(v any) string {
	s, _ := json.Marshal(v)
	u16 := utf16.Encode([]rune(string(s)))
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

var sha512Pool = sync.Pool{New: func() any { return sha512.New() }}

// bruteSplit:单 split nonce 扫描,sha512(chunk+q)==target,q+1 = attempt_count
func bruteSplit(ctx context.Context, chunk, target string, start int64, progress func(int64)) (int64, error) {
	tgt, err := hex.DecodeString(target)
	if err != nil {
		return 0, fmt.Errorf("bad target %q", target)
	}
	var dig [64]byte
	for q := start; ; q++ {
		if q&0xFFFF == 0 {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			default:
			}
		}
		h := sha512Pool.Get().(interface {
			Write([]byte) (int, error)
			Sum([]byte) []byte
			Reset()
		})
		h.Reset()
		h.Write([]byte(chunk))
		h.Write([]byte(fmt.Sprint(q)))
		sum := h.Sum(nil)
		copy(dig[:], sum)
		sha512Pool.Put(h)
		if hexEqual(dig[:], tgt) {
			return q + 1, nil
		}
		if progress != nil && q&0xFFFFF == 0xFFFFF {
			progress(q - start + 1)
		}
	}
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

// grindSplits:所有 split 全并行扫 nonce(start 起,各 split 各自区间)
func grindSplits(ctx context.Context, chunks []string, targets []string, start int64) ([]int64, error) {
	res := make([]int64, len(chunks))
	errCh := make(chan error, 1)
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	// 用 GOMAXPROCS 决定并行度
	_ = runtime.GOMAXPROCS(0)
	for i := range chunks {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			ac, err := bruteSplit(ctx2, chunks[i], targets[i], start, nil)
			if err != nil {
				select {
				case errCh <- err:
					cancel()
				default:
				}
				return
			}
			res[i] = ac
		}()
	}
	wg.Wait()
	select {
	case err := <-errCh:
		return nil, err
	default:
	}
	return res, nil
}

// runArkWorker:goja 里跑官方 sequence worker,btoa 拦截第一个长 latin1 输入
// = utf16le(JSON.stringify(transform(answers))) → 返回该 JSON(raw)
func (m *sherlockMint) runArkWorker(src string, wm any, timeout time.Duration) (json.RawMessage, error) {
	r := goja.New()
	r.SetMaxCallStackSize(1 << 20)
	var captured string
	_ = r.Set("btoa", func(call goja.FunctionCall) goja.Value {
		s := call.Argument(0).String()
		if len(s) > 200 && captured == "" {
			captured = s
		}
		return r.ToValue(base64.StdEncoding.EncodeToString([]byte(s)))
	})
	_ = r.Set("atob", func(call goja.FunctionCall) goja.Value {
		b, _ := base64.StdEncoding.DecodeString(call.Argument(0).String())
		return r.ToValue(string(b))
	})
	_ = r.Set("postMessage", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("addEventListener", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("removeEventListener", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("setTimeout", func(call goja.FunctionCall) goja.Value { return r.ToValue(1) })
	_ = r.Set("clearTimeout", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("setInterval", func(call goja.FunctionCall) goja.Value { return r.ToValue(1) })
	_ = r.Set("clearInterval", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("importScripts", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = r.Set("performance", map[string]any{"now": func() float64 { return float64(time.Now().UnixMilli()) }})
	_ = r.Set("crypto", map[string]any{
		"getRandomValues": func(call goja.FunctionCall) goja.Value {
			arr := call.Argument(0).ToObject(r)
			if arr == nil {
				return call.Argument(0)
			}
			l := int(arr.Get("length").ToInteger())
			for i := 0; i < l; i++ {
				_ = arr.Set(fmt.Sprint(i), i*2654435761%256)
			}
			return call.Argument(0)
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
	timer := time.AfterFunc(timeout, func() { r.Interrupt("worker timeout") })
	if _, err := r.RunString(src); err != nil {
		timer.Stop()
		return nil, fmt.Errorf("worker eval: %w", err)
	}
	wmJ, _ := json.Marshal(map[string]any{"type": "start", "data": wm})
	if _, err := r.RunString(fmt.Sprintf(`(typeof onmessage==='function'?onmessage({data:%s}):self.onmessage&&self.onmessage({data:%s}))`, wmJ, wmJ)); err != nil {
		// worker 可能抛,但 transform 可能已 btoa 出来
		_ = err
	}
	// microtask 收尾
	_, _ = r.RunString(`void 0`)
	timer.Stop()
	if captured == "" {
		return nil, fmt.Errorf("btoa capture empty")
	}
	raw, err := base64.StdEncoding.DecodeString(captured)
	if err != nil {
		return nil, err
	}
	// utf16le → utf8
	u16 := make([]uint16, len(raw)/2)
	for i := range u16 {
		u16[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
	}
	return json.RawMessage([]byte(string(utf16.Decode(u16)))), nil
}

// solveArkPows:对 sid 会话执行完整 pows 链。
// 返回 action:'challenge'(进入图像)|'done'(会话已通过)|'error'
func (m *sherlockMint) solveArkPows(ctx context.Context, sid string) (string, error) {
	st, raw, err := m.arkReq("GET", arkHost+"/pows/setup?session_token="+url.QueryEscape(sid), map[string]string{"referer": arkEnfRef}, "")
	if err != nil {
		return "", err
	}
	if st != 200 {
		return "", fmt.Errorf("pows/setup %d: %.200s", st, raw)
	}
	var setup powSetup
	if err := json.Unmarshal(raw, &setup); err != nil || setup.PowToken == "" {
		return "", fmt.Errorf("pows/setup bad: %.200s", raw)
	}
	m.vlog(fmt.Sprintf("pows setup splits=%d timeout=%d type=%s", len(setup.WorkConfig.Splits), setup.Timeout, setup.WorkType))
	st2, seqRaw, err := m.arkReq("GET", setup.Sequence, map[string]string{"referer": arkEnfRef}, "")
	if err != nil || st2 != 200 {
		return "", fmt.Errorf("sequence %d: %.200s", st2, seqRaw)
	}
	src := string(seqRaw)
	powToken := setup.PowToken
	workCfg := setup.WorkConfig

	for round := 0; round < 8; round++ {
		t0 := time.Now()
		_, _, _ = m.arkReq("POST", arkHost+"/pows/started", map[string]string{
			"content-type": "application/json", "origin": arkHost, "referer": arkEnfRef,
		}, jsonStr(map[string]any{"session_token": sid, "pow_token": powToken, "round": round, "time": time.Now().UnixMilli()}))

		// 阶段 A:worker 瞬跑 → j
		wmA := map[string]any{"type": 1, "itimeout": 1000, "seed": workCfg.Seed, "startingNonce": 0,
			"targetHashData": []any{map[string]any{"targetHashData": strings.Repeat("0", 128)}}}
		var seedAny any
		_ = json.Unmarshal(workCfg.Seed, &seedAny)
		wmA["seed"] = seedAny
		jRaw, err := m.runArkWorker(src, wmA, 8*time.Second)
		if err != nil {
			return "", fmt.Errorf("worker j: %w", err)
		}
		var j any
		if err := json.Unmarshal(jRaw, &j); err != nil {
			return "", fmt.Errorf("j parse: %w", err)
		}
		h := utf16Base64(j)
		chunks := splitChunks(h, len(workCfg.Splits))
		targets := make([]string, len(workCfg.Splits))
		for i := range workCfg.Splits {
			targets[i] = workCfg.Splits[i].TargetHash
		}
		start := workCfg.StartingNonce
		m.vlog(fmt.Sprintf("pow round%d chunks=%d start=%d", round, len(chunks), start))

		// 阶段 B:全并行暴破
		ts := time.Now()
		results, err := grindSplits(ctx, chunks, targets, start)
		if err != nil {
			return "", fmt.Errorf("grind: %w", err)
		}
		execMs := time.Since(ts).Milliseconds()
		if execMs < 1 {
			execMs = 1
		}
		m.vlog(fmt.Sprintf("pow round%d grind %dms", round, execMs))
		for i, ac := range results {
			_, _, _ = m.arkReq("POST", arkHost+"/pows/split", map[string]string{
				"content-type": "application/json", "origin": arkHost, "referer": arkEnfRef,
			}, jsonStr(map[string]any{
				"session_token": sid, "pow_token": powToken, "round": round, "time": time.Now().UnixMilli(),
				"split_num": i, "execution_time": execMs,
				"hash_rate": int64(float64(ac-start) / (float64(execMs) / 1000)), "result": ac,
			}))
		}

		// 阶段 C:再跑 worker → finalTransform = transform([...j, z])
		jArr, ok := j.([]any)
		if !ok {
			jArr = []any{j}
		}
		z := map[string]any{}
		for i, ac := range results {
			z[fmt.Sprint(i)] = ac
		}
		wmB := map[string]any{"type": 1, "itimeout": 1000, "startingNonce": 0,
			"targetHashData": []any{map[string]any{"targetHashData": strings.Repeat("0", 128)}},
			"seed":           append(jArr, z)}
		finRaw, err := m.runArkWorker(src, wmB, 8*time.Second)
		if err != nil {
			return "", fmt.Errorf("worker final: %w", err)
		}
		var fin any
		if err := json.Unmarshal(finRaw, &fin); err != nil {
			return "", fmt.Errorf("final parse: %w", err)
		}
		var totalIters int64
		for _, ac := range results {
			totalIters += ac - start
		}
		execTotal := time.Since(t0).Milliseconds()
		if execTotal < 1 {
			execTotal = 1
		}
		result := make([]any, len(results))
		for i, ac := range results {
			result[i] = map[string]any{"target_hash": targets[i], "attempt_count": ac}
		}
		checkBody := map[string]any{
			"pow_token": powToken, "session_token": sid,
			"hash_rate":      float64(totalIters) / (float64(execTotal) / 1000),
			"execution_time": execTotal,
			"transform":      fin,
			"result":         result,
		}
		cs, craw, err := m.arkReq("POST", arkHost+"/pows/check", map[string]string{
			"content-type": "text/plain;charset=UTF-8", "origin": arkHost, "referer": arkEnfRef,
		}, jsonStr(checkBody))
		if err != nil {
			return "", err
		}
		var ck map[string]any
		_ = json.Unmarshal(craw, &ck)
		action, _ := ck["action"].(string)
		m.vlog(fmt.Sprintf("pows/check %d action=%s %.150s", cs, action, craw))
		switch {
		case action == "challenge":
			return "challenge", nil
		case action == "done" || action == "pass" || ck["token"] != nil:
			return "done", nil
		case action == "next" || action == "NEXT":
			if pt, _ := ck["pow_token"].(string); pt != "" {
				powToken = pt
			}
			if wc, ok2 := ck["work_config"].(map[string]any); ok2 {
				if rb, _ := json.Marshal(wc); rb != nil {
					var cfg struct {
						Seed          json.RawMessage `json:"seed"`
						StartingNonce int64           `json:"starting_nonce"`
						Splits        []struct {
							TargetHash string `json:"target_hash"`
						} `json:"splits"`
					}
					if json.Unmarshal(rb, &cfg) == nil {
						workCfg.Seed = cfg.Seed
						workCfg.StartingNonce = cfg.StartingNonce
						workCfg.Splits = cfg.Splits
					}
				}
			}
			if seq, _ := ck["sequence"].(string); seq != "" {
				if st3, b, e := m.arkReq("GET", seq, map[string]string{"referer": arkEnfRef}, ""); e == nil && st3 == 200 {
					src = string(b)
				}
			}
			continue
		default:
			return "done", nil
		}
	}
	return "done", nil
}

func jsonStr(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
