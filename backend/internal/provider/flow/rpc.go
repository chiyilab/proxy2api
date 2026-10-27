package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mrand "math/rand"
	"net/url"
	"regexp"
	"strings"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
)

// 上游风控类错误：可重试、不应判定账号失效。
var (
	// ErrUnusualActivity Google 判定「异常活动」（登录/打码/出口 IP 频次过高时出现）。
	ErrUnusualActivity = errors.New("flow: 上游判定异常活动（账号临时风控）")
	// ErrTooMuchTraffic 频次超限。
	ErrTooMuchTraffic = errors.New("flow: 上游频次超限")
)

// Flow 前端 RPC（batchexecute）。生成视频实际走这条路：
//
//	GET  /project/{id}                         取 bl=boq_labs-ai-sandbox-frontend_xxx 和 "FdrFJe":"sid"
//	POST /_/AiSandboxAngularFrontend/data/batchexecute?rpcids=..&source-path=..&bl=..&f.sid=..&_reqid=..&rt=c
//	 body f.req=[[[rpcid, <argument json>, null, "generic"]]]（form-urlencoded）
const flowBatchExecutePath = "/_/AiSandboxAngularFrontend/data/batchexecute"

var (
	reBootloader   = regexp.MustCompile(`boq_labs-ai-sandbox-frontend_[A-Za-z0-9_.-]+`)
	reFrontSession = regexp.MustCompile(`"FdrFJe":"(-?[0-9]+)"`)
	// WIZ_global_data.SNlM0e 就是 batchexecute 的 at（XSRF token）
	reATToken = regexp.MustCompile(`"SNlM0e"\s*:\s*"((?:\\.|[^"\\])+)"`)
	// 有的渲染把 SNlM0e 写成 SNlM0e='...' 或带转义的 \x22 形式
	reATToken2 = regexp.MustCompile(`SNlM0e['"]?\s*[:=]\s*['"]([A-Za-z0-9_:.\-]+)['"]`)
	// batchexecute 首次响应里的 XSRF token：["xsrf","..."]
	reXSRF = regexp.MustCompile(`\["xsrf"\s*,\s*"((?:\\.|[^"\\])*)"`)
	// 登出页标记：右上角 Sign in 按钮 / ServiceLogin 链接
	reSignedOut = regexp.MustCompile(`aria-label="Sign in"|aria-label="登录"`)
	// 登出页里的 ServiceLogin 地址（含 osid=1，走它能铸 OSID cookie）
	reServiceLogin = regexp.MustCompile(`href="(https://accounts\.google\.com/ServiceLogin[^"]+)"`)
)

type bootstrapInfo struct {
	Bootloader string
	Session    string
	AT         string
	SignedOut  bool
	LoginURL   string
}

// Bootstrap 拉一次页面，取出 batchexecute 需要的 bl / f.sid / at。
// at（SNlM0e）在不同渲染里可能被转义成 \x22 或 \u003d 形式，多模式重试。
func (c *ProtoClient) Bootstrap(ctx context.Context, projectID string) (*bootstrapInfo, error) {
	path := "/projects"
	if strings.TrimSpace(projectID) != "" {
		path = "/project/" + strings.TrimSpace(projectID)
	}
	var lastErr error
	var best *bootstrapInfo
	candidates := []string{path}
	if path != "/projects" {
		candidates = append(candidates, "/projects")
	}
	for attempt := 0; attempt < 3; attempt++ {
		for _, p := range candidates {
			info, err := c.bootstrapOnce(ctx, p)
			if err != nil {
				lastErr = err
				continue
			}
			if best == nil {
				best = info
			}
			if info.AT != "" {
				// 项目页优先；退而求其次用 /projects 的 at 也行（同一会话）
				if strings.HasPrefix(p, "/project/") || best.AT == "" {
					best = info
				}
				return best, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	if best != nil {
		return best, nil // at 可能为空：交给 CallRPC 的 xsrf 重试
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("flow: bootstrap 失败")
}

func (c *ProtoClient) bootstrapOnce(ctx context.Context, path string) (*bootstrapInfo, error) {
	req, err := fhttp.NewRequestWithContext(ctx, fhttp.MethodGet, flowAPIBase+path, nil)
	if err != nil {
		return nil, err
	}
	// 对齐 flow2api：bootstrap 是普通网页请求，只带 Accept/Referer/UA/Cookie，
	// 不带 Origin/Sec-Fetch（带了会拿到不同的 HTML，里面没有 WIZ_global_data）。
	ua := c.ua
	if ua == "" {
		ua = flowUserAgent
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Referer", flowAPIBase+"/")
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Cookie", c.cookie)
	resp, err := c.doWithCookies(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	c.absorbCookies(resp)
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	text := string(raw)
	bl := reBootloader.FindString(text)
	sid := ""
	if m := reFrontSession.FindStringSubmatch(text); len(m) > 1 {
		sid = m[1]
	}
	at := ""
	for _, re := range []*regexp.Regexp{reATToken, reATToken2} {
		if m := re.FindStringSubmatch(text); len(m) > 1 {
			at = m[1]
			break
		}
	}
	if bl == "" || sid == "" {
		return nil, fmt.Errorf("flow: bootstrap 缺少 bl/f.sid（status=%d, len=%d）", resp.StatusCode, len(raw))
	}
	info := &bootstrapInfo{Bootloader: bl, Session: sid, AT: at}
	if reSignedOut.MatchString(text) {
		info.SignedOut = true
		if m := reServiceLogin.FindStringSubmatch(text); len(m) > 1 {
			info.LoginURL = strings.ReplaceAll(m[1], "&amp;", "&")
		}
	}
	return info, nil
}

// MintSession 用 ServiceLogin 的 osid=1 握手铸 flow.google.com 的 OSID 会话
// cookie（aistudio 导入的凭据通常没有 OSID，flow 侧 batchexecute 会 401）。
// 手动跟重定向链，沿途吸收 Set-Cookie；落回 flow.google.com 即成功。
func (c *ProtoClient) MintSession(ctx context.Context, info *bootstrapInfo) error {
	loginURL := info.LoginURL
	if loginURL == "" {
		cont := url.QueryEscape(flowAPIBase + flowProjectPath)
		loginURL = "https://accounts.google.com/ServiceLogin?passive=1209600&osid=1&continue=" + cont + "&followup=" + cont
	}
	c.http.SetFollowRedirect(false)
	defer c.http.SetFollowRedirect(true)
	ua := c.ua
	if ua == "" {
		ua = flowUserAgent
	}
	target := loginURL
	for hop := 0; hop < 12; hop++ {
		req, err := fhttp.NewRequestWithContext(ctx, fhttp.MethodGet, target, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		req.Header.Set("Referer", flowAPIBase+"/")
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Cookie", c.cookie)
		resp, err := c.doWithCookies(req)
		if err != nil {
			return err
		}
		c.absorbCookies(resp)
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		loc := resp.Header.Get("Location")
		if loc == "" {
			break
		}
		u, err := url.Parse(loc)
		if err != nil {
			return fmt.Errorf("flow: mint session 重定向地址非法: %w", err)
		}
		if u.Host == "" {
			base, _ := url.Parse(target)
			u = base.ResolveReference(u)
		}
		host := strings.ToLower(u.Hostname())
		if !strings.HasSuffix(host, ".google.com") && host != "google.com" {
			return fmt.Errorf("flow: mint session 重定向出 google 域（%s），凭据可能已失效", host)
		}
		target = u.String()
		if host == "flow.google.com" && strings.Contains(c.cookie, "OSID=") {
			return nil
		}
	}
	if strings.Contains(c.cookie, "OSID=") || strings.Contains(c.cookie, "__Secure-OSID=") {
		return nil
	}
	return errors.New("flow: mint session 未拿到 OSID（凭据可能已失效）")
}

// CallRPC 调一次 batchexecute，返回响应原文。
// flow2api 的做法：第一次可以不带 at；服务端会在帧里回 ["xsrf","<token>"]，
// 拿它当 at 再发一次才是真正执行的那次。
func (c *ProtoClient) CallRPC(ctx context.Context, info *bootstrapInfo, sourcePath, rpcID string, argument any) (string, error) {
	argJSON, err := json.Marshal(argument)
	if err != nil {
		return "", err
	}
	// Google 的 batchexecute 约定：argument 必须是“字符串化的 JSON”，不是对象本身
	argString, _ := json.Marshal(string(argJSON))
	freq := fmt.Sprintf(`[[["%s",%s,null,"generic"]]]`, rpcID, string(argString))

	post := func(at string) (string, int, error) {
		form := url.Values{}
		form.Set("f.req", freq)
		if at != "" {
			form.Set("at", at)
		}
		q := url.Values{}
		q.Set("rpcids", rpcID)
		q.Set("source-path", sourcePath)
		q.Set("bl", info.Bootloader)
		q.Set("f.sid", info.Session)
		q.Set("hl", "en")
		q.Set("_reqid", fmt.Sprintf("%d", 10000+mrand.Intn(80000)))
		q.Set("rt", "c")
		target := flowAPIBase + flowBatchExecutePath + "?" + q.Encode()
		req, err := fhttp.NewRequestWithContext(ctx, fhttp.MethodPost, target, strings.NewReader(form.Encode()))
		if err != nil {
			return "", 0, err
		}
		c.decorate(req)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
		req.Header.Set("x-same-domain", "1")
		resp, err := c.doWithCookies(req)
		if err != nil {
			return "", 0, err
		}
		defer resp.Body.Close()
		c.absorbCookies(resp)
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		return string(raw), resp.StatusCode, nil
	}

	body, status, err := post(info.AT)
	if err != nil {
		return "", err
	}
	// 首次响应里通常带 xsrf（即便返回 401/400），用它重试一次
	if m := reXSRF.FindStringSubmatch(body); len(m) > 1 {
		token := strings.ReplaceAll(m[1], `\"`, `"`)
		if token != info.AT {
			info.AT = token
			if retried, st2, err2 := post(token); err2 == nil {
				return retried, nil
			} else {
				return retried, fmt.Errorf("flow: batchexecute %s HTTP %d", rpcID, st2)
			}
		}
	}
	if status != 200 {
		return body, fmt.Errorf("flow: batchexecute %s HTTP %d", rpcID, status)
	}
	return body, nil
}

// BuildVideoTextArgument 文生视频（rpc=YhhmEf）的参数数组。
func BuildVideoTextArgument(projectID, prompt, modelKey, aspect, recaptcha, sessionID string) []any {
	aspectValue := 2 // landscape
	switch strings.ToUpper(aspect) {
	case "PORTRAIT", "9:16":
		aspectValue = 1
	case "SQUARE", "1:1":
		aspectValue = 0
	}
	// 真实抓包：promptMessage = [null, null, [[["提示词"]]]]
	promptMessage := []any{nil, nil, []any{[]any{[]any{prompt}}}}
	metadata := []any{nil, nil, nil, nil, sessionID, strings.ToUpper(NewBatchID())}
	request := []any{
		promptMessage,
		modelKey,
		aspectValue,
		nil,
		metadata,
		nil,
		nil, // outputSpec
		nil, // resolution
	}
	projectContext := []any{
		nil, 22, nil, nil, nil, projectID, nil, nil, nil, nil,
		[]any{recaptcha, 1},
	}
	return []any{
		[]any{request},
		projectContext,
		[]any{strings.ToUpper(NewBatchID()), 2},
	}
}

// ParseBatchResponse 解析 batchexecute 长度前缀帧：)]}' 头之后每行一帧，
// 行首是字节数，JSON 数组才是有效帧。返回全部帧。
func ParseBatchResponse(raw string) ([]any, error) {
	var frames []any
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "[") {
			continue
		}
		var f any
		if err := json.Unmarshal([]byte(line), &f); err == nil {
			frames = append(frames, f)
		}
	}
	if len(frames) == 0 {
		return nil, errors.New("flow: batchexecute 响应不是 JSON")
	}
	return frames, nil
}

// BatchPayload 在帧里找 ["wrb.fr", rpcID, "<内层JSON字符串>"]，解出负载。
func BatchPayload(frames []any, rpcID string) (any, error) {
	for _, frame := range frames {
		items, ok := frame.([]any)
		if !ok {
			continue
		}
		for _, item := range items {
			row, ok := item.([]any)
			if !ok || len(row) < 3 || row[0] != "wrb.fr" || row[1] != rpcID {
				continue
			}
			s, _ := row[2].(string)
			if s == "" {
				// wrb.fr 负载为空 + row[5] 带错误详情 = RPC 级拒绝。
				// 形如 [7,null,[["type.googleapis.com/google.rpc.ErrorInfo",["PUBLIC_ERROR_XXX"]]]]
				if len(row) > 5 && row[5] != nil {
					if reason := rpcErrorReason(row[5]); reason != "" {
						// 风控类错误用哨兵错误包一层，方便上层退避重试/不判死
						switch reason {
						case "PUBLIC_ERROR_UNUSUAL_ACTIVITY":
							return nil, fmt.Errorf("%w（RPC %s）", ErrUnusualActivity, rpcID)
						case "PUBLIC_ERROR_TOO_MUCH_TRAFFIC":
							return nil, fmt.Errorf("%w（RPC %s）", ErrTooMuchTraffic, rpcID)
						}
						return nil, fmt.Errorf("flow: RPC %s 被拒绝: %s", rpcID, reason)
					}
					return nil, fmt.Errorf("flow: RPC %s 被拒绝: code=%v", rpcID, row[5])
				}
				return nil, fmt.Errorf("flow: RPC %s 返回空负载", rpcID)
			}
			var payload any
			if err := json.Unmarshal([]byte(s), &payload); err != nil {
				return nil, errors.New("flow: batchexecute 内层负载不是 JSON")
			}
			return payload, nil
		}
	}
	return nil, fmt.Errorf("flow: batchexecute 没有 %s 的负载帧", rpcID)
}

// rpcErrorReason 从 wrb.fr 错误详情里提取 PUBLIC_ERROR_* 原因串。
func rpcErrorReason(v any) string {
	re := regexp.MustCompile(`PUBLIC_ERROR_[A-Z_]+`)
	b, _ := json.Marshal(v)
	if m := re.Find(b); len(m) > 0 {
		return string(m)
	}
	return ""
}
