package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"math"
	"math/rand"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/provider"
	"github.com/cyi-cc/proxy2api/backend/internal/provider/chatgpt"
	"github.com/cyi-cc/proxy2api/backend/internal/service"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
	"github.com/cyi-cc/proxy2api/backend/internal/util/imageproc"
)

// /v1 协议面：OpenAI 原生 Images 接口。
//
//	POST /v1/images/generations   文生图（JSON）
//	POST /v1/images/edits         图生图 / 局部重绘（multipart）
//	GET  /v1/models               已启用模型（OpenAI 格式）
//
// 鉴权：Authorization: Bearer <令牌明文>，库内只存 sha256。
// 上游只有 ChatGPT 一个 provider；产物统一以 b64_json 返回并落库。

const (
	imageMaxJSON    = 4 << 20
	imageMaxUpload  = 32 << 20 // 单个文件
	imageMaxBody    = 64 << 20 // edits 整个请求体
	imageMaxRefs    = 16       // OpenAI gpt-image 参考图上限
	attemptTimeout  = 10 * time.Minute
	maxAttempts     = 10
	maxPromptRunes  = 32000
	maxImageSide    = 8192
	minImageSide    = 64
	defaultImagePx  = 1024
	upstreamQuality = "1K"
)

var (
	errNoImageModel = errors.New("没有可用的图片模型")
	errNoAccount    = errors.New("暂无可用账号（全部满载/限额/失效）")
	errImageTooBig  = errors.New("图片过大")
)

// 后处理动态闸门：槽位随容器内存占用伸缩——空着就跑 48 并发吃满
// CPU，吃紧收到 4 并发保命。轻活（生成会话）涨多少都不怕，重活
// 只留内存吃得下的数量。cgroup 读不到时退回固定 16。
// v1LogMu 串行化 request_logs 写入：WAL 只有一个写者，
// 并发 INSERT/UPDATE 互等 busy_timeout 会静默丢行。
var v1LogMu sync.Mutex

var (
	postprocCap      atomic.Int64
	postprocInflight atomic.Int64
	sysCPUPct        atomic.Int64  // CPU 使用率（100=1 核打满）
	sysMemUsedBytes  atomic.Uint64 // 容器内存用量
	sysMemMaxBytes   atomic.Uint64 // 容器内存上限
)

func init() {
	postprocCap.Store(16)
	service.PostprocSnapshot = func() (int64, int64) {
		return postprocInflight.Load(), postprocCap.Load()
	}
	service.SystemSnapshot = func() (int64, uint64, uint64) {
		return sysCPUPct.Load(), sysMemUsedBytes.Load(), sysMemMaxBytes.Load()
	}
	go func() {
		var lastCPU uint64
		for range time.Tick(2 * time.Second) {
			cur, max, ok := cgroupMemUsage()
			if ok {
				sysMemUsedBytes.Store(cur)
				sysMemMaxBytes.Store(max)
			}
			if u, uok := cgroupCPUUsec(); uok && lastCPU > 0 {
				sysCPUPct.Store(int64((u - lastCPU) * 100 / 2_000_000))
			}
			if u, uok := cgroupCPUUsec(); uok {
				lastCPU = u
			}
			var c int64
			switch {
			case !ok || max == 0:
				c = 16
			case cur*100/max < 50:
				c = 48
			case cur*100/max < 65:
				c = 32
			case cur*100/max < 80:
				c = 16
			case cur*100/max < 90:
				c = 8
			default:
				c = 4
			}
			postprocCap.Store(c)
		}
	}()
}

// cgroupMemUsage 读容器内存用量：v2 → memory.current/memory.max，
// v1 → usage_in_bytes/limit_in_bytes；max 读不到用 /proc/meminfo 兜底。
func cgroupMemUsage() (cur, max uint64, ok bool) {
	read := func(p string) (uint64, error) {
		b, err := os.ReadFile(p)
		if err != nil {
			return 0, err
		}
		s := strings.TrimSpace(string(b))
		if s == "max" {
			return 0, errors.New("unlimited")
		}
		return strconv.ParseUint(s, 10, 64)
	}
	if c, err := read("/sys/fs/cgroup/memory.current"); err == nil {
		cur = c
		if m, err := read("/sys/fs/cgroup/memory.max"); err == nil {
			return cur, m, true
		}
	} else if c, err := read("/sys/fs/cgroup/memory/memory.usage_in_bytes"); err == nil {
		cur = c
		if m, err := read("/sys/fs/cgroup/memory/memory.limit_in_bytes"); err == nil {
			return cur, m, true
		}
	}
	return cur, 0, cur > 0
}

// cgroupCPUUsec 读容器累计 CPU 微秒：v2 cpu.stat usage_usec，
// v1 cpuacct.usage（纳秒换算）。
func cgroupCPUUsec() (uint64, bool) {
	if b, err := os.ReadFile("/sys/fs/cgroup/cpu.stat"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "usage_usec ") {
				v, perr := strconv.ParseUint(strings.TrimSpace(line[11:]), 10, 64)
				return v, perr == nil
			}
		}
	}
	if b, err := os.ReadFile("/sys/fs/cgroup/cpuacct/cpuacct.usage"); err == nil {
		v, perr := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
		return v / 1000, perr == nil
	}
	return 0, false
}

func postprocAcquire() {
	for {
		if n := postprocInflight.Load(); n < postprocCap.Load() && postprocInflight.CompareAndSwap(n, n+1) {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}

type V1 struct {
	Q   *store.Queries
	Cfg *config.Config
}

func RegisterV1Routes(f *fun.Fun, v1 *V1) error {
	routes := []struct {
		method, path string
		h            fun.RouteHandler
	}{
		{"POST", "/v1/images/generations", v1ImageGenerations(v1)},
		{"POST", "/v1/images/generations/", v1ImageGenerations(v1)},
		{"POST", "/v1/images/edits", v1ImageEdits(v1)},
		{"POST", "/v1/images/edits/", v1ImageEdits(v1)},
		{"GET", "/v1/models", v1Models(v1)},
	}
	for _, r := range routes {
		if err := f.BindRoute(r.method, r.path, r.h); err != nil {
			return err
		}
	}
	return nil
}

// ---- 基础 ----

func writeJSON(c *fun.RouteCtx, status int, body any) {
	c.RequestCtx.Response.Header.SetContentType("application/json; charset=utf-8")
	c.RequestCtx.SetStatusCode(status)
	b, _ := json.Marshal(body)
	_, _ = c.RequestCtx.Write(b)
}

// oaErr OpenAI 错误格式：{error:{message,type,param,code}}。
func oaErr(c *fun.RouteCtx, status int, typ, param, code, msg string) {
	e := map[string]any{"message": msg, "type": typ}
	if param != "" {
		e["param"] = param
	}
	if code != "" {
		e["code"] = code
	}
	writeJSON(c, status, map[string]any{"error": e})
}

func truncPrompt(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 500 {
		return string(r[:500]) + "…"
	}
	return string(r)
}

func truncErrMsg(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

func (v1 *V1) authenticate(c *fun.RouteCtx) (*store.Token, int, string) {
	parts := strings.Fields(string(c.RequestCtx.Request.Header.Peek("Authorization")))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return nil, http.StatusUnauthorized, "无效的 API Key"
	}
	sum := sha256.Sum256([]byte(parts[1]))
	token, err := v1.Q.GetTokenByKeyHash(context.Background(), hex.EncodeToString(sum[:]))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, http.StatusUnauthorized, "无效的 API Key"
	}
	if err != nil {
		return nil, http.StatusInternalServerError, "鉴权服务异常"
	}
	if token.Enabled != 1 {
		return nil, http.StatusForbidden, "令牌已停用"
	}
	if token.ExpireAt != nil && *token.ExpireAt != "" {
		if exp, err := time.Parse("2006-01-02 15:04:05", *token.ExpireAt); err == nil && time.Now().UTC().After(exp) {
			return nil, http.StatusUnauthorized, "令牌已过期"
		}
	}
	if token.QuotaTotal > 0 && token.QuotaUsed >= token.QuotaTotal {
		return nil, http.StatusTooManyRequests, "令牌额度已用尽"
	}
	return &token, http.StatusOK, ""
}

// ---- POST /v1/images/generations ----

func v1ImageGenerations(v1 *V1) fun.RouteHandler {
	return func(c *fun.RouteCtx) error {
		token, status, msg := v1.authenticate(c)
		if token == nil {
			oaErr(c, status, "authentication_error", "", "invalid_api_key", msg)
			return nil
		}
		if len(c.RequestCtx.PostBody()) > imageMaxJSON {
			oaErr(c, http.StatusRequestEntityTooLarge, "invalid_request_error", "", "body_too_large", "请求体过大")
			return nil
		}
		var d dto.ImageGenerationDto
		if err := json.Unmarshal(c.RequestCtx.PostBody(), &d); err != nil {
			oaErr(c, http.StatusBadRequest, "invalid_request_error", "", "invalid_json", "请求体不是合法 JSON")
			return nil
		}
		in := imageInput{
			model: d.Model, prompt: d.Prompt, n: d.N, size: d.Size,
			responseFormat: d.ResponseFormat, outputFormat: d.OutputFormat,
			background: d.Background,
		}
		v1.handleImageRequest(c, token, in)
		return nil
	}
}

// ---- POST /v1/images/edits ----

func v1ImageEdits(v1 *V1) fun.RouteHandler {
	return func(c *fun.RouteCtx) error {
		token, status, msg := v1.authenticate(c)
		if token == nil {
			oaErr(c, status, "authentication_error", "", "invalid_api_key", msg)
			return nil
		}
		if len(c.RequestCtx.PostBody()) > imageMaxBody {
			oaErr(c, http.StatusRequestEntityTooLarge, "invalid_request_error", "", "body_too_large", "请求体过大")
			return nil
		}
		form, err := c.RequestCtx.Request.MultipartFormWithLimit(imageMaxBody)
		if err != nil {
			oaErr(c, http.StatusBadRequest, "invalid_request_error", "", "invalid_multipart",
				"edits 必须使用 multipart/form-data 提交")
			return nil
		}
		defer c.RequestCtx.Request.RemoveMultipartFormFiles()

		in := imageInput{
			model:          formValue(form, "model"),
			prompt:         formValue(form, "prompt"),
			n:              atoiDefault(formValue(form, "n"), 1),
			size:           formValue(form, "size"),
			responseFormat: formValue(form, "response_format"),
			outputFormat:   formValue(form, "output_format"),
			background:     formValue(form, "background"),
		}

		files := append([]*multipart.FileHeader{}, form.File["image"]...)
		files = append(files, form.File["image[]"]...)
		if len(files) == 0 {
			oaErr(c, http.StatusBadRequest, "invalid_request_error", "image", "missing_image", "image 不能为空")
			return nil
		}
		if len(files) > imageMaxRefs {
			oaErr(c, http.StatusBadRequest, "invalid_request_error", "image", "too_many_images",
				fmt.Sprintf("参考图最多 %d 张", imageMaxRefs))
			return nil
		}
		for _, fh := range files {
			data, mime, rerr := readImagePart(fh)
			if rerr != nil {
				oaErr(c, http.StatusBadRequest, "invalid_request_error", "image", "invalid_image", rerr.Error())
				return nil
			}
			in.refs = append(in.refs, downscaleRef(dto.RefData{Data: data, MIME: mime}))
		}
		if masks := form.File["mask"]; len(masks) > 0 {
			data, _, rerr := readImagePart(masks[0])
			if rerr != nil {
				oaErr(c, http.StatusBadRequest, "invalid_request_error", "mask", "invalid_mask", rerr.Error())
				return nil
			}
			if _, _, derr := imageproc.Decode(data); derr != nil {
				oaErr(c, http.StatusBadRequest, "invalid_request_error", "mask", "invalid_mask", "mask 图片无法解码")
				return nil
			}
			in.mask = data
		}
		v1.handleImageRequest(c, token, in)
		return nil
	}
}

type imageInput struct {
	model          string
	prompt         string
	n              int
	size           string
	responseFormat string
	outputFormat   string
	background     string
	refs           []dto.RefData
	mask           []byte
}

func (v1 *V1) handleImageRequest(c *fun.RouteCtx, token *store.Token, in imageInput) {
	prompt := strings.TrimSpace(in.prompt)
	if prompt == "" {
		oaErr(c, http.StatusBadRequest, "invalid_request_error", "prompt", "missing_prompt", "prompt 不能为空")
		return
	}
	if utf8.RuneCountInString(prompt) > maxPromptRunes {
		oaErr(c, http.StatusBadRequest, "invalid_request_error", "prompt", "prompt_too_long",
			fmt.Sprintf("prompt 超长（上限 %d 字符）", maxPromptRunes))
		return
	}
	if len(in.refs) > imageMaxRefs {
		oaErr(c, http.StatusBadRequest, "invalid_request_error", "image", "too_many_images",
			fmt.Sprintf("参考图最多 %d 张", imageMaxRefs))
		return
	}

	format := strings.ToLower(strings.TrimSpace(in.responseFormat))
	if format == "" {
		format = "url"
	}
	if format != "url" && format != "b64_json" {
		oaErr(c, http.StatusBadRequest, "invalid_request_error", "response_format", "invalid_format",
			"response_format 只支持 url 或 b64_json")
		return
	}
	outFormat := strings.ToLower(strings.TrimSpace(in.outputFormat))
	if outFormat != "" && outFormat != "png" && outFormat != "jpeg" && outFormat != "jpg" && outFormat != "webp" {
		oaErr(c, http.StatusBadRequest, "invalid_request_error", "output_format", "invalid_format",
			"output_format 只支持 png / jpeg / webp")
		return
	}
	if strings.EqualFold(strings.TrimSpace(in.background), "transparent") {
		outFormat = "png"
	}

	n := in.n
	if n <= 0 {
		n = 1
	}
	if n > 10 {
		oaErr(c, http.StatusBadRequest, "invalid_request_error", "n", "invalid_n", "n 必须在 1 到 10 之间")
		return
	}

	ctx := context.Background()
	model, spec, err := v1.resolveImageModel(ctx, in.model)
	if err != nil {
		oaErr(c, http.StatusBadRequest, "invalid_request_error", "model", "model_not_found", err.Error())
		return
	}
	width, height, explicit, err := parseSize(in.size)
	if err != nil {
		oaErr(c, http.StatusBadRequest, "invalid_request_error", "size", "invalid_size", err.Error())
		return
	}
	ratio := ""
	if explicit {
		ratio = ratioString(width, height)
	}
	quality := upstreamQuality
	if len(spec.Qualities) > 0 && strings.TrimSpace(spec.Qualities[0]) != "" {
		quality = spec.Qualities[0]
	}

	// 计费：按张预扣，全部生成成功即结算；任何失败路径由 defer 退回。
	// 余额读的是系统设置里的全局余额，与令牌额度互不影响。
	settled := true
	chargeCents := int64(n) * service.BillingPriceCents(v1.Q)
	if chargeCents > 0 {
		ok, cerr := service.ReserveBalance(v1.Q, chargeCents)
		if cerr != nil {
			log.Printf("billing reserve failed: %v", cerr)
			oaErr(c, http.StatusInternalServerError, "server_error", "", "billing_error", "计费服务异常")
			return
		}
		if !ok {
			oaErr(c, http.StatusTooManyRequests, "insufficient_quota", "", "insufficient_quota", "余额不足，请联系管理员充值")
			return
		}
		settled = false
		defer func() {
			if !settled {
				service.RefundBalance(v1.Q, chargeCents)
			}
		}()
	}

	clientIP := c.RequestCtx.RemoteIP().String()
	params := fmt.Sprintf("%dx%d · n=%d", width, height, n)
	if in.size == "" || strings.EqualFold(strings.TrimSpace(in.size), "auto") {
		params = fmt.Sprintf("auto · n=%d", n)
	}
	if len(in.refs) > 0 {
		params += fmt.Sprintf(" · 图片%d", len(in.refs))
	}
	tid := token.ID
	logRow, lerr := v1.Q.InsertRequestLog(ctx, store.InsertRequestLogParams{
		TokenID: &tid, Model: model.PublicName, Prompt: truncPrompt(prompt), Params: params,
		Status: "running", ClientIp: &clientIP, UpstreamUrl: "https://chatgpt.com/backend-api",
	})
	if lerr != nil {
		log.Printf("request log insert failed: %v", lerr)
	}
	started := time.Now()
	logStatus, logErr := "failed", "客户端断流"
	var logAccountID *int64
	defer func() {
		v1LogMu.Lock()
		defer v1LogMu.Unlock()
		// WAL 单写者：600 并发同时写日志会挤兑 busy_timeout 丢行，
		// 进程内串行化（单次 ~1ms）比各连接互等锁更稳。
		if uerr := v1.Q.UpdateRequestLog(context.Background(), store.UpdateRequestLogParams{
			ID: logRow, Status: logStatus, Error: logErr, AccountID: logAccountID,
			DurationMs: time.Since(started).Milliseconds(),
		}); uerr != nil {
			log.Printf("request log update failed id=%d: %v", logRow, uerr)
		}
		service.CountRequestResult(v1.Q, started.UTC().Format("2006-01-02"), logStatus == "succeeded")
	}()

	// usage 输入侧：上游 ChatGPT Web 不回 token 数，按 OpenAI 官方口径估算。
	// 文本沿用文本对话的 runes/2 粗估；参考图按 GPT-4.1 输入图 patch 算法。
	textTokens := int64(utf8.RuneCountInString(prompt)) / 2
	var imageTokens, outTokens int64
	for _, r := range in.refs {
		imageTokens += inputImageTokens(r.Data)
	}

	items := make([]dto.ImageData, 0, n)
	for i := 0; i < n; i++ {
		// 生成+产物落地一体重试：生成成功的 URL 下载被掐流/解码失败
		// 时换号重新生成，最多 3 轮（下载内部还有 4 次重试兜底）。
		var item dto.ImageData
		var mErr error
		for mTry := 0; mTry < 3 && item.B64JSON == ""; mTry++ {
			res, account, gerr := v1.generateImageOnce(ctx, model, prompt, ratio, quality, in.refs)
			if account != nil {
				aid := account.ID
				logAccountID = &aid
			}
			if gerr != nil {
				mErr = gerr
				break
			}
			// 统一 b64：下载上游产物 → 可选缩放/mask → base64 → 落库。
			// 整段进 postproc 闸门：单张峰值上百 MB，无闸门会打爆内存。
			func() {
				postprocAcquire()
				defer postprocInflight.Add(-1)

				// 产物落地成位图：内联数据直接解码；URL 走流式下载，
				// 边下边解不整包进内存。
				var img image.Image
				var derr error
				if len(res.Data) == 0 {
					img, derr = v1.downloadResultImage(ctx, account, res.URL)
				} else {
					img, _, derr = imageproc.Decode(res.Data)
					res.Data = nil // 解码后原始字节立即释放
				}
				if derr != nil {
					mErr = fmt.Errorf("产物解码失败: %w", derr)
					return
				}
				out, _, perr := processDecoded(img, in.mask, firstRefBytes(in.refs), width, height, explicit, outFormat)
				if perr != nil {
					mErr = fmt.Errorf("产物处理失败: %w", perr)
					return
				}
				ow, oh := width, height
				if !explicit {
					ow, oh = img.Bounds().Dx(), img.Bounds().Dy()
				}
				outTokens += outputImageTokens(ow, oh, quality)
				item = dto.ImageData{B64JSON: base64.StdEncoding.EncodeToString(out)}
				mErr = nil
			}()
		}
		if item.B64JSON == "" {
			logErr = truncErrMsg(mErr.Error(), 300)
			if mErr == nil {
				logErr = "产物处理失败"
			}
			status, typ, code, msg := imageError(mErr)
			oaErr(c, status, typ, "", code, msg)
			return
		}
		items = append(items, item)
	}
	settled = true
	logStatus, logErr = "succeeded", ""
	_ = v1.Q.IncrModelSuccess(ctx, model.PublicName)
	inputTokens := textTokens + imageTokens
	writeJSON(c, http.StatusOK, dto.ImageResponse{
		Created: time.Now().Unix(),
		Data:    items,
		Usage: &dto.ImageUsage{
			TotalTokens:  inputTokens + outTokens,
			InputTokens:  inputTokens,
			OutputTokens: outTokens,
			InputTokensDetail: dto.ImageInputTokenDetails{
				TextTokens:  textTokens,
				ImageTokens: imageTokens,
			},
		},
	})
}

// generateImageOnce 按号池轮询生成一张图；失败自动换号，最多 maxAttempts 次。
// 只返回上游产物地址（不下载），由 /v1/images/{id} 带凭据转发。
func (v1 *V1) generateImageOnce(ctx context.Context, model store.Model, prompt, ratio, quality string, refs []dto.RefData) (dto.GeneratedResult, *store.ProviderAccount, error) {
	accounts, err := v1.Q.ListDispatchableAccounts(ctx, model.Provider)
	if err != nil {
		return dto.GeneratedResult{}, nil, err
	}
	if len(accounts) == 0 {
		return dto.GeneratedResult{}, nil, errNoAccount
	}
	p := &chatgpt.Client{}
	skipped := map[int64]struct{}{}
	var lastAccount *store.ProviderAccount
	var lastErr error = errNoAccount
	attempts := 0
	// 随机起点扫描：快照顺序对所有请求相同，都从列表头开始扫
	// 会让前排账号被几百个请求重复争抢；每个请求从不同位置开始
	// 才算真正轮询。
	start := 0
	if len(accounts) > 1 {
		start = rand.Intn(len(accounts))
	}

	for round := 0; ; round++ {
		roundAttempts := attempts
		for i := range accounts {
			a := &accounts[(start+i)%len(accounts)]
			if _, ok := skipped[a.ID]; ok {
				continue
			}
			if a.QuotaRemaining != nil && *a.QuotaRemaining <= 0 {
				continue
			}
			if attempts >= maxAttempts {
				break
			}
			cred, derr := service.DecryptAccount(v1.Cfg.DataSecret, *a)
			if derr != nil {
				skipped[a.ID] = struct{}{}
				lastErr = derr
				_ = v1.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{
					Status: "failed", Note: "凭据解密失败", ID: a.ID,
				})
				continue
			}
			if !service.TryAcquireRunning(a.ID, a.Concurrency) {
				continue // 并发位被占：原子抢占，不再先查后加
			}
			attempts++
			lastAccount = a
			_ = v1.Q.IncrAccountRunning(ctx, a.ID)
			res, retryable, rerr := v1.runImageAttempt(ctx, a, p, cred, model.UpstreamModel, prompt, ratio, quality, refs)
			service.DecrRunning(a.ID)

			if rerr == nil {
				_ = v1.Q.AccountOutcome(ctx, store.AccountOutcomeParams{SuccessCount: 1, ID: a.ID})
				_, _ = v1.Q.ConsumeAccountQuota(ctx, a.ID)
				return res, a, nil
			}
			_ = v1.Q.AccountOutcome(ctx, store.AccountOutcomeParams{FailedCount: 1, ID: a.ID})
			lastErr = rerr
			log.Printf("images attempt failed account=%d(%s) model=%s err=%v",
				a.ID, a.Name, model.UpstreamModel, rerr)

			switch {
			case errors.Is(rerr, chatgpt.ErrAuth):
				skipped[a.ID] = struct{}{}
				attempts-- // 凭据失效不占换号次数
				_ = v1.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{
					Status: "failed", Note: "凭据失效（401）", ID: a.ID,
				})
				// 401 当场异步重登：救得活下一轮自动复活，
				// 救不活维持 failed 由轮询继续重试。
				go func(acc store.ProviderAccount) {
					_ = service.ReloginAccount(context.Background(), v1.Q, v1.Cfg.DataSecret, acc)
				}(*a)
			case errors.Is(rerr, chatgpt.ErrLimited):
				skipped[a.ID] = struct{}{}
				attempts--
				_, _ = v1.Q.MarkAccountLimited(ctx, store.MarkAccountLimitedParams{
					Note: "上游额度耗尽", ID: a.ID, Provider: a.Provider,
				})
			case errors.Is(rerr, chatgpt.ErrContentPolicy):
				// 上游审核是随机的：同一条 prompt 500 并发里 ~1.4% 被掐，
				// 其余全部放行——换号重试有真实收益。全部号都拒才算真死。
				skipped[a.ID] = struct{}{}
				continue
			default:
				if retryable || errors.Is(rerr, provider.ErrTimeout) {
					continue
				}
				return dto.GeneratedResult{}, a, rerr
			}
		}
		// 小号池重走：本轮有真实失败且次数未满，等 3s 再试，避免瞬时断连直接判死。
		if attempts > roundAttempts && attempts < maxAttempts {
			select {
			case <-time.After(3 * time.Second):
			case <-ctx.Done():
				return dto.GeneratedResult{}, lastAccount, lastErr
			}
			continue
		}
		break
	}
	return dto.GeneratedResult{}, lastAccount, lastErr
}

func (v1 *V1) runImageAttempt(ctx context.Context, a *store.ProviderAccount, p *chatgpt.Client, cred, model, prompt, ratio, quality string, refs []dto.RefData) (dto.GeneratedResult, bool, error) {
	// 生图代理跟随设置页上游代理：配了就走代理，没配直连。
	// 数据中心 IP 被上游影子限流时换代理出口是唯一能验证的手段。
	genProxy, _ := service.ResolveUpstreamProxy(ctx, v1.Q)
	attCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	results, retryable, err := p.Generate(attCtx, cred, genProxy, model, prompt, ratio, quality, refs)
	if err != nil {
		if attCtx.Err() == context.DeadlineExceeded {
			return dto.GeneratedResult{}, true, fmt.Errorf("%w: 上游生成超时（10分钟）", provider.ErrTimeout)
		}
		return dto.GeneratedResult{}, retryable, err
	}
	for _, r := range results {
		if r.URL != "" || len(r.Data) > 0 {
			return r, false, nil
		}
	}
	return dto.GeneratedResult{}, true, errors.New("上游未返回产物")
}

// ---- GET /v1/models ----

func v1Models(v1 *V1) fun.RouteHandler {
	return func(c *fun.RouteCtx) error {
		if _, status, msg := v1.authenticate(c); status != http.StatusOK {
			vividErr(c, status, 4011, msg)
			return nil
		}
		models, err := v1.Q.ListModels(context.Background())
		if err != nil {
			vividErr(c, http.StatusInternalServerError, 5001, "Failed to load models")
			return nil
		}
		out := make([]dto.V1ModelItem, 0, len(models))
		for _, m := range models {
			if m.Enabled != 1 || m.Deleted != 0 {
				continue
			}
			spec := parseModelSpec(m.Spec)
			if spec.Kind != "" && spec.Kind != "image" {
				continue
			}
			item := dto.V1ModelItem{
				ID: m.PublicName, Kind: "image", Qualities: spec.Qualities,
				RefImages: spec.RefImages, RefVideos: spec.RefVideos, RefAudios: spec.RefAudios,
				RefVideoSeconds: spec.RefVideoSeconds, RefAudioSeconds: spec.RefAudioSeconds,
			}
			if item.Qualities == nil {
				item.Qualities = []string{}
			}
			if item.RefImages == 0 {
				// 规格未标参考图上限时按上游真实能力放行（GPT 图像支持参考图）。
				item.RefImages = imageMaxRefs
			}
			out = append(out, item)
		}
		writeJSON(c, http.StatusOK, out)
		return nil
	}
}

// ---- 模型/尺寸/结果工具 ----

func (v1 *V1) resolveImageModel(ctx context.Context, requested string) (store.Model, dto.ChannelModelSpec, error) {
	name := strings.TrimSpace(requested)
	aliases := map[string]string{
		"dall-e-2": "gpt-image-2", "dall-e-3": "gpt-image-2",
		"gpt-image-1": "gpt-image-2", "gpt-image-1-mini": "gpt-image-2",
		"gpt-image-1.5": "gpt-image-2",
	}
	candidates := []string{}
	if name != "" {
		candidates = append(candidates, name)
	}
	if alias, ok := aliases[strings.ToLower(name)]; ok && alias != name {
		candidates = append(candidates, alias)
	}
	for _, cand := range candidates {
		m, err := v1.Q.GetEnabledModel(ctx, cand)
		if err != nil {
			continue
		}
		spec := parseModelSpec(m.Spec)
		if (m.Provider == "" || m.Provider == "openai") && (spec.Kind == "" || spec.Kind == "image") {
			m.Provider = "openai"
			return m, spec, nil
		}
	}

	// 兜底：全库只有一个已启用图片模型时直接用它（兼容 NewAPI 的通用模型名）。
	models, err := v1.Q.ListModels(ctx)
	if err != nil {
		return store.Model{}, dto.ChannelModelSpec{}, errNoImageModel
	}
	var found *store.Model
	var foundSpec dto.ChannelModelSpec
	for i := range models {
		m := models[i]
		if m.Enabled != 1 || m.Deleted != 0 {
			continue
		}
		if m.Provider != "" && m.Provider != "openai" {
			continue
		}
		spec := parseModelSpec(m.Spec)
		if spec.Kind != "" && spec.Kind != "image" {
			continue
		}
		if found != nil {
			return store.Model{}, dto.ChannelModelSpec{}, errNoImageModel
		}
		m.Provider = "openai"
		found, foundSpec = &m, spec
	}
	if found == nil {
		return store.Model{}, dto.ChannelModelSpec{}, errNoImageModel
	}
	return *found, foundSpec, nil
}

func parseModelSpec(raw string) dto.ChannelModelSpec {
	var spec dto.ChannelModelSpec
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &spec)
	}
	return spec
}

// parseSize 解析 size：WidthxHeight、2K/4K（正方形），空/auto 视为上游默认。
// 返回 explicit=false 表示不强制缩放，保留上游原始尺寸。
func parseSize(size string) (int, int, bool, error) {
	s := strings.ToLower(strings.TrimSpace(size))
	if s == "" || s == "auto" {
		return defaultImagePx, defaultImagePx, false, nil
	}
	if strings.HasSuffix(s, "k") {
		k, err := strconv.Atoi(strings.TrimSuffix(s, "k"))
		if err != nil || k <= 0 {
			return 0, 0, false, fmt.Errorf("size 无效: %s", size)
		}
		side := k * 1024
		if side > maxImageSide {
			return 0, 0, false, fmt.Errorf("size 超过上限 %dpx", maxImageSide)
		}
		return side, side, true, nil
	}
	parts := strings.Split(s, "x")
	if len(parts) != 2 {
		return 0, 0, false, fmt.Errorf("size 无效: %s（须为 WxH，如 1024x1024）", size)
	}
	w, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || w < minImageSide || h < minImageSide {
		return 0, 0, false, fmt.Errorf("size 无效: %s（宽高须 >= %d）", size, minImageSide)
	}
	if w > maxImageSide || h > maxImageSide {
		return 0, 0, false, fmt.Errorf("size 超过上限 %dx%d", maxImageSide, maxImageSide)
	}
	return w, h, true, nil
}

func ratioString(w, h int) string {
	g := gcd(w, h)
	if g <= 0 {
		return "1:1"
	}
	return fmt.Sprintf("%d:%d", w/g, h/g)
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	if a < 0 {
		return -a
	}
	return a
}

// outputImageTokens 官方生图 token 公式：rows·(cols+1)，patch 边长随档位
// 64/32/16（low/medium/high，对应号池 1K/2K/4K）。1024² medium→1056、
// high→4160，与 OpenAI 价格表一致；非标准尺寸按同一公式外推。
func outputImageTokens(w, h int, quality string) int64 {
	patch := 64
	switch strings.ToUpper(strings.TrimSpace(quality)) {
	case "4K", "HIGH", "XHIGH", "MAX":
		patch = 16
	case "2K", "MEDIUM", "STANDARD", "HD":
		patch = 32
	}
	rows := int64((h + patch - 1) / patch)
	cols := int64((w + patch - 1) / patch)
	return rows * (cols + 1)
}

// inputImageTokens 输入图 token：GPT-4.1 口径，先等比收进 2048²，
// 再把短边压到 ≤768，按 32px patch 计数。解码失败按 0。
func inputImageTokens(data []byte) int64 {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0
	}
	w, h := float64(cfg.Width), float64(cfg.Height)
	if s := 2048 / math.Max(w, h); s < 1 {
		w, h = w*s, h*s
	}
	if s := 768 / math.Min(w, h); s < 1 {
		w, h = w*s, h*s
	}
	return int64(math.Ceil(w/32)) * int64(math.Ceil(h/32))
}

func imageError(err error) (status int, typ, code, msg string) {
	var ue *provider.UserError
	switch {
	case errors.Is(err, errNoAccount):
		return http.StatusServiceUnavailable, "server_error", "no_account", errNoAccount.Error()
	case errors.Is(err, chatgpt.ErrAuth):
		return http.StatusUnauthorized, "authentication_error", "credential_invalid", "账号凭据失效，请联系管理员"
	case errors.Is(err, chatgpt.ErrLimited):
		return http.StatusTooManyRequests, "rate_limit_error", "quota_exhausted", "上游账号额度耗尽，请稍后重试"
	case errors.Is(err, chatgpt.ErrContentPolicy):
		return http.StatusBadRequest, "invalid_request_error", "content_policy_violation", "提示词被上游内容审核拒绝"
	case errors.As(err, &ue) && ue.Msg != "":
		return http.StatusBadGateway, "upstream_error", "upstream_failed", ue.Msg
	}
	return http.StatusBadGateway, "upstream_error", "upstream_failed", "上游生成失败：" + truncErrMsg(err.Error(), 200)
}

func formValue(form *multipart.Form, key string) string {
	if form == nil {
		return ""
	}
	if v := form.Value[key]; len(v) > 0 {
		return strings.TrimSpace(v[0])
	}
	return ""
}

func atoiDefault(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	return def
}

func readImagePart(fh *multipart.FileHeader) ([]byte, string, error) {
	if fh.Size > imageMaxUpload {
		return nil, "", errImageTooBig
	}
	f, err := fh.Open()
	if err != nil {
		return nil, "", errors.New("读取上传图片失败")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, imageMaxUpload+1))
	if err != nil {
		return nil, "", errors.New("读取上传图片失败")
	}
	if len(data) > imageMaxUpload {
		return nil, "", errImageTooBig
	}
	mime := http.DetectContentType(data)
	if !strings.HasPrefix(mime, "image/") {
		return nil, "", errors.New("不是受支持的图片格式（PNG/JPEG/WebP/GIF）")
	}
	return data, mime, nil
}

// ---- 产物转发与后处理：图片本身不落盘 ----

// taskCredential 取任务源账号的解密凭据；上游直链需要它才能下载。
func (v1 *V1) taskCredential(ctx context.Context, accountID int64) (string, error) {
	if accountID <= 0 {
		return "", errors.New("任务缺少源账号")
	}
	a, err := v1.Q.GetProviderAccount(ctx, accountID)
	if err != nil {
		return "", err
	}
	return service.DecryptAccount(v1.Cfg.DataSecret, a)
}

// downloadResultImage 流式拉上游产物并直接解码成位图（带账号凭据，
// 下载+解码一体重试 3 次）：上游直链偶发返回 HTML/截断流，只在传输层
// 重试抓不到，解码失败同样重下。
func (v1 *V1) downloadResultImage(ctx context.Context, account *store.ProviderAccount, url string) (image.Image, error) {
	if account == nil {
		return nil, errors.New("账号不存在")
	}
	cred, err := service.DecryptAccount(v1.Cfg.DataSecret, *account)
	if err != nil {
		return nil, err
	}
	p := &chatgpt.Client{}
	var lastErr error
	// 直连下载在高并发下会被上游掐流（body 读到一半停住），
	// 单次 90s 快速判死 + 4 次重试。
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(2 * time.Second)
		}
		dlCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
		rc, _, derr := p.DownloadStream(dlCtx, cred, "", url)
		if derr == nil {
			img, _, derr := imageproc.DecodeReader(rc)
			rc.Close()
			cancel()
			if derr == nil {
				return img, nil
			}
			lastErr = fmt.Errorf("产物解码失败: %w", derr)
			continue
		}
		cancel()
		lastErr = derr
	}
	return nil, lastErr
}

// processImage 解码 + 可选 mask 合成 + 目标尺寸缩放，再编码为请求格式。
func processImage(data, mask, source []byte, width, height int, explicit bool, outFormat string) ([]byte, string, error) {
	img, _, err := imageproc.Decode(data)
	if err != nil {
		return nil, "", err
	}
	return processDecoded(img, mask, source, width, height, explicit, outFormat)
}

// processDecoded 已解码图片的处理：mask → 缩放 → 编码。
// 每个中间产物在下一阶段消费完立即归还像素池，不拖到请求结束。
func processDecoded(img image.Image, mask, source []byte, width, height int, explicit bool, outFormat string) ([]byte, string, error) {
	var release []image.Image
	defer func() {
		for _, i := range release {
			imageproc.Release(i)
		}
	}()
	if len(mask) > 0 && len(source) > 0 {
		orig, _, e1 := imageproc.Decode(source)
		m, _, e2 := imageproc.Decode(mask)
		if e1 == nil && e2 == nil {
			img = imageproc.ApplyMask(img, orig, m)
			release = append(release, img)
		}
	}
	if explicit && width > 0 && height > 0 {
		img = imageproc.Resize(img, width, height)
		release = append(release, img)
	}
	out, mime, err := imageproc.Encode(img, outFormat)
	return out, mime, err
}

// downscaleRef 参考图入口瘦身：最长边压到 1280px 并重编码。
// 参考图原始字节在生成+重试全程都被持有（一张最多 32MB），上游出图
// 又是 1K，先瘦身既省常驻内存又省上传带宽。解码失败原样放行。
func downscaleRef(d dto.RefData) dto.RefData {
	img, _, err := imageproc.Decode(d.Data)
	if err != nil {
		return d
	}
	b := img.Bounds()
	long := max(b.Dx(), b.Dy())
	const maxSide = 1280
	if long <= maxSide {
		return d
	}
	rimg := imageproc.Resize(img, b.Dx()*maxSide/long, b.Dy()*maxSide/long)
	defer imageproc.Release(rimg)
	out, mime, err := imageproc.Encode(rimg, "")
	if err != nil {
		return d
	}
	return dto.RefData{Data: out, MIME: mime, Key: d.Key}
}

func firstRefBytes(refs []dto.RefData) []byte {
	if len(refs) == 0 {
		return nil
	}
	return refs[0].Data
}

func parseDBUnix(s string) int64 {
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		return 0
	}
	return t.Unix()
}
