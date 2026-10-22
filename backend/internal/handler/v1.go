package handler

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/vivid2api/backend/internal/config"
	"github.com/cyi-cc/vivid2api/backend/internal/dto"
	"github.com/cyi-cc/vivid2api/backend/internal/provider"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/adobe"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/aistudio"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/chatgpt"
	"github.com/cyi-cc/vivid2api/backend/internal/service"
	"github.com/cyi-cc/vivid2api/backend/internal/store"
)

// /v1 协议面（号池对 vividai 渠道暴露的标准上游契约）：
//
//	POST /v1/uploads   参考素材预签名（本端 PUT 短链，存 blobs）
//	GET  /v1/models    可售模型：映射 public_name + 上游规格
//	GET  /v1/balance   404 未实现：转发号池无余额概念，下游显示 "-"
//	POST /v1/generate  生成：选号 → refs 重传 → NDJSON 流转发
//
// 鉴权：Authorization: Bearer <令牌明文>，库内只存 sha256。

const (
	v1MaxBody  = 1 << 20
	v1CacheTTL = 60 * time.Second
	presignTTL = 30 * time.Minute
	// maxAccountAttempts 单请求最多尝试的账号数（对齐老 vividai
	// job_executor 的 maxChannelAttempts=3）：只计真正的可重试失败
	// （网络/5xx/超时）；凭据失效、限额、解密失败跳过不占次数。
	maxAccountAttempts = 3
	// attemptTimeoutImage/attemptTimeoutVideo 单次账号尝试预算（对齐
	// 老 vividai jobImageTimeout=10min / jobVideoTimeout=60min）。
	attemptTimeoutImage = 10 * time.Minute
	attemptTimeoutVideo = 60 * time.Minute
)

type V1 struct {
	Q   *store.Queries
	Up  *service.UpstreamClient
	Cfg *config.Config

	mu          sync.Mutex
	modelsCache []byte
	modelsAt    time.Time
}

func RegisterV1Routes(f *fun.Fun, v1 *V1) error {
	for _, binding := range []error{
		f.BindRoute("POST", "/v1/uploads", v1Uploads(v1)),
		f.BindRoute("PUT", "/v1/upload/*", v1UploadPut(v1)),
		f.BindRoute("GET", "/v1/file/*", v1FileGet(v1)),
		f.BindRoute("GET", "/v1/models", v1Models(v1)),
		f.BindRoute("GET", "/v1/balance", v1Balance(v1)),
		f.BindRoute("POST", "/v1/generate", v1Generate(v1)),
	} {
		if binding != nil {
			return binding
		}
	}
	return nil
}

// ---- 基础 ----

func v1JSON(ctx *fun.RouteCtx, status int, body any) {
	ctx.RequestCtx.Response.Header.SetContentType("application/json; charset=utf-8")
	ctx.RequestCtx.SetStatusCode(status)
	b, _ := json.Marshal(body)
	ctx.RequestCtx.Write(b) //nolint:errcheck
}

func v1Err(ctx *fun.RouteCtx, status, code int, msg string) {
	v1JSON(ctx, status, map[string]any{
		"error": map[string]any{"code": strconv.Itoa(code), "message": msg},
	})
}

// truncPrompt 提示词入库截断：日志只用于排障回看，500 字符足够定位。
func truncPrompt(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 500 {
		return string(r[:500]) + "…"
	}
	return string(r)
}

// truncErrMsg 失败帧错误文案截断：防超长堆栈/换行污染下行日志展示。
func truncErrMsg(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ") // 压平空白（换行/制表）
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// logParams 日志参数列：比例 · 档位 · 参考素材数（老版 "1:1 · 2K · 图片1" 同款）。
func logParams(d dto.GenerateDto) string {
	parts := []string{}
	if d.Ratio != nil && *d.Ratio != "" {
		parts = append(parts, *d.Ratio)
	}
	if d.Quality != "" {
		parts = append(parts, d.Quality)
	}
	if n := len(d.Refs); n > 0 {
		parts = append(parts, fmt.Sprintf("图片%d", n))
	}
	return strings.Join(parts, " · ")
}

// authenticate Bearer 令牌 → tokens 行：sha256 比对 + 启用 + 未过期 + 额度余量。
func (v1 *V1) authenticate(c *fun.RouteCtx) (*store.Token, int, string) {
	if !service.Licensed() {
		return nil, http.StatusServiceUnavailable, "服务未授权"
	}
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

// ---- POST /v1/uploads ----

var uploadKinds = map[string]string{
	"image": "image/",
	"video": "video/",
	"audio": "audio/",
}

var mimeExt = map[string]string{
	"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "image/gif": "gif",
	"video/mp4": "mp4", "video/quicktime": "mov", "video/webm": "webm",
	"audio/mpeg": "mp3", "audio/wav": "wav", "audio/x-m4a": "m4a", "audio/mp4": "m4a", "audio/ogg": "ogg",
}

func v1Uploads(v1 *V1) func(*fun.RouteCtx) error {
	return func(c *fun.RouteCtx) error {
		token, status, msg := v1.authenticate(c)
		if token == nil {
			v1Err(c, status, 4011, msg)
			return nil
		}
		if len(c.RequestCtx.PostBody()) > v1MaxBody {
			v1Err(c, http.StatusRequestEntityTooLarge, 4001, "请求体过大")
			return nil
		}
		var d dto.PresignRefDto
		if err := json.Unmarshal(c.RequestCtx.PostBody(), &d); err != nil {
			v1Err(c, http.StatusBadRequest, 4001, "请求体不是合法 JSON")
			return nil
		}
		prefix, ok := uploadKinds[d.Kind]
		if !ok || !strings.HasPrefix(strings.ToLower(d.Mime), prefix) {
			v1Err(c, http.StatusBadRequest, 4001, "参考素材类型或格式不支持")
			return nil
		}
		ext := mimeExt[strings.ToLower(d.Mime)]
		if ext == "" {
			ext = "bin"
		}
		uuid := randHex(16)
		key := fmt.Sprintf("%d/refs/%s.%s", token.ID, uuid, ext)
		// 签发本端 PUT /v1/upload/{key} 的 HMAC 短链，服务端收存进 blobs 表。
		url := v1.signedURL(c, "PUT", "/v1/upload/"+key, presignTTL)
		v1JSON(c, http.StatusOK, dto.PresignView{
			Uuid:      uuid,
			Key:       key,
			Url:       url,
			ExpiresAt: time.Now().Add(presignTTL).Unix(),
		})
		return nil
	}
}

// ---- PUT /v1/upload/{key}：转发上传（HMAC 短链，免 Bearer）----

func v1UploadPut(v1 *V1) func(*fun.RouteCtx) error {
	return func(c *fun.RouteCtx) error {
		key := strings.TrimPrefix(string(c.RequestCtx.Path()), "/v1/upload/")
		if key == "" || !v1.verifySignedURL(c, "PUT", "/v1/upload/"+key) {
			v1Err(c, http.StatusForbidden, 4011, "上传链接无效或已过期")
			return nil
		}
		mime := string(c.RequestCtx.Request.Header.ContentType())
		if mime == "" {
			mime = mimeOfExt(key[strings.LastIndex(key, ".")+1:])
		}
		body := c.RequestCtx.PostBody()
		if len(body) > 32<<20 {
			v1Err(c, http.StatusRequestEntityTooLarge, 4001, "文件过大")
			return nil
		}
		if err := v1.putBlob(key, mime, body); err != nil {
			v1Err(c, http.StatusInternalServerError, 5001, "上传失败")
			return nil
		}
		v1JSON(c, http.StatusOK, map[string]any{"ok": true})
		return nil
	}
}

// ---- GET /v1/file/{key}：转发下载（HMAC 短链，免 Bearer）----

func v1FileGet(v1 *V1) func(*fun.RouteCtx) error {
	return func(c *fun.RouteCtx) error {
		key := strings.TrimPrefix(string(c.RequestCtx.Path()), "/v1/file/")
		if key == "" || !v1.verifySignedURL(c, "GET", "/v1/file/"+key) {
			v1Err(c, http.StatusForbidden, 4011, "链接无效或已过期")
			return nil
		}
		body, mime, err := v1.getBlob(key)
		if err != nil {
			v1Err(c, http.StatusNotFound, 4004, "文件不存在")
			return nil
		}
		if mime != "" {
			c.RequestCtx.Response.Header.SetContentType(mime)
		}
		c.RequestCtx.Response.Header.Set("Content-Length", strconv.Itoa(len(body)))
		c.RequestCtx.Response.Header.Set("Cache-Control", "private, max-age=3600")
		_, _ = c.RequestCtx.Write(body)
		return nil
	}
}

// ---- 本地对象存取：产物/参考图全部落 blobs 表，经 /v1/file 签名链出 ----

func (v1 *V1) putBlob(key, mime string, data []byte) error {
	return v1.Q.PutBlob(context.Background(), store.PutBlobParams{Key: key, Mime: mime, Data: data})
}

func (v1 *V1) getBlob(key string) ([]byte, string, error) {
	row, err := v1.Q.GetBlob(context.Background(), key)
	if err != nil {
		return nil, "", err
	}
	return row.Data, row.Mime, nil
}

// ---- HMAC 短链：方法+路径+过期签名 ----

func (v1 *V1) signedURL(c *fun.RouteCtx, method, path string, ttl time.Duration) string {
	exp := time.Now().Add(ttl).Unix()
	sig := v1.sign(method, path, exp)
	scheme := "https"
	if string(c.RequestCtx.Request.URI().Scheme()) != "" {
		scheme = string(c.RequestCtx.Request.URI().Scheme())
	}
	host := string(c.RequestCtx.Request.Host())
	return fmt.Sprintf("%s://%s%s?exp=%d&sig=%s", scheme, host, path, exp, sig)
}

func (v1 *V1) sign(method, path string, exp int64) string {
	h := hmac.New(sha256.New, []byte(v1.Cfg.DataSecret))
	fmt.Fprintf(h, "%s\n%s\n%d", method, path, exp)
	return hex.EncodeToString(h.Sum(nil))
}

func (v1 *V1) verifySignedURL(c *fun.RouteCtx, method, path string) bool {
	expStr := string(c.RequestCtx.QueryArgs().Peek("exp"))
	sig := string(c.RequestCtx.QueryArgs().Peek("sig"))
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || sig == "" || time.Now().Unix() > exp {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(sig), []byte(v1.sign(method, path, exp))) == 1
}

// ---- GET /v1/models ----

// 模型列表 = 已启用映射的 public_name → 导入时存下的 spec 快照
// （库内数据，不打上游；规格变化走「拉取上游模型」重导刷新）。
func v1Models(v1 *V1) func(*fun.RouteCtx) error {
	return func(c *fun.RouteCtx) error {
		if _, status, msg := v1.authenticate(c); status != http.StatusOK {
			v1Err(c, status, 4011, msg)
			return nil
		}
		mappings, err := v1.Q.ListModels(context.Background())
		if err != nil {
			v1Err(c, http.StatusInternalServerError, 5001, "模型加载失败")
			return nil
		}
		out := make([]dto.V1ModelItem, 0, len(mappings))
		for _, m := range mappings {
			if m.Enabled != 1 || m.Spec == "" {
				continue
			}
			var spec dto.ChannelModelSpec
			if json.Unmarshal([]byte(m.Spec), &spec) != nil {
				continue
			}
			item := dto.V1ModelItem{
				ID: m.PublicName, Kind: spec.Kind, Qualities: spec.Qualities,
				RefImages: spec.RefImages, RefVideos: spec.RefVideos, RefAudios: spec.RefAudios,
				RefVideoSeconds: spec.RefVideoSeconds, RefAudioSeconds: spec.RefAudioSeconds,
			}
			if item.Qualities == nil {
				item.Qualities = []string{}
			}
			if spec.Duration != nil {
				item.Duration = spec.Duration
			}
			out = append(out, item)
		}
		v1JSON(c, http.StatusOK, out)
		return nil
	}
}

// ---- GET /v1/balance ----

// 转发号池不实现余额：上游渠道按配额调度，无账户余额概念。
// 404 = 下游按「上游未实现」处理，管理端余额列显示 "-" 而不是误导性聚合数。
func v1Balance(v1 *V1) func(*fun.RouteCtx) error {
	return func(c *fun.RouteCtx) error {
		if _, status, msg := v1.authenticate(c); status != http.StatusOK {
			v1Err(c, status, 4011, msg)
			return nil
		}
		v1Err(c, http.StatusNotFound, 4004, "not implemented")
		return nil
	}
}

// ---- POST /v1/generate ----
//
// 账号转发模式：模型名 → enabled 映射（spec/分档价）→ 挑一个可调度
// provider_account（openai：normal + active + 并发未满 + 配额非零）→
// chatgpt 客户端直连上游出图/出文 → 产物入 RustFS 私有桶换预签名 GET →
// NDJSON 终态帧 {jobId,status,result,creditsCharged}。
// 全程同步：NDJSON 首帧 jobId 先行，25s 心跳空行防中间盒掐断。

func v1Generate(v1 *V1) func(*fun.RouteCtx) error {
	return func(c *fun.RouteCtx) error {
		token, status, msg := v1.authenticate(c)
		if token == nil {
			v1Err(c, status, 4011, msg)
			return nil
		}
		if len(c.RequestCtx.PostBody()) > v1MaxBody {
			v1Err(c, http.StatusRequestEntityTooLarge, 4001, "请求体过大")
			return nil
		}
		var d dto.GenerateDto
		if err := json.Unmarshal(c.RequestCtx.PostBody(), &d); err != nil {
			v1Err(c, http.StatusBadRequest, 4001, "请求体不是合法 JSON")
			return nil
		}
		if d.JobId != nil && *d.JobId != "" {
			v1Err(c, http.StatusBadRequest, 4001, "账号池转发为同步任务，不支持重连续等")
			return nil
		}
		if strings.TrimSpace(d.Model) == "" || strings.TrimSpace(d.Prompt) == "" {
			v1Err(c, http.StatusBadRequest, 4001, "model/prompt 不能为空")
			return nil
		}
		if utf8.RuneCountInString(d.Prompt) > 5000 {
			v1Err(c, http.StatusBadRequest, 4001, "prompt 超长（上限 5000 字符）")
			return nil
		}
		clientIP := c.RequestCtx.RemoteIP().String()

		mapping, err := v1.Q.GetEnabledModel(context.Background(), d.Model)
		if err != nil {
			v1Err(c, http.StatusBadRequest, 4001, "模型不存在或未开放")
			return nil
		}
		var spec dto.ChannelModelSpec
		if mapping.Spec != "" {
			_ = json.Unmarshal([]byte(mapping.Spec), &spec)
		}
		kind := spec.Kind
		if kind == "" {
			kind = "image"
		}
		// 规格校验：档位必须在 spec 档位内（空 = 取首个），参考素材按图/视/音
		// 分类计数不得超上限（上限 0 = 该类型不支持）
		if len(spec.Qualities) > 0 {
			if d.Quality == "" {
				d.Quality = spec.Qualities[0]
			} else {
				ok := false
				for _, q := range spec.Qualities {
					if q == d.Quality {
						ok = true
						break
					}
				}
				if !ok {
					v1Err(c, http.StatusBadRequest, 4001, "quality 不在该模型可用档位内")
					return nil
				}
			}
		}
		if len(d.Refs) > 0 {
			var nImg, nVid, nAud int64
			for _, key := range d.Refs {
				mime := mimeOfExt(key[strings.LastIndex(key, ".")+1:])
				switch {
				case strings.HasPrefix(mime, "image/"):
					nImg++
				case strings.HasPrefix(mime, "video/"):
					nVid++
				case strings.HasPrefix(mime, "audio/"):
					nAud++
				}
			}
			if nImg > spec.RefImages || nVid > spec.RefVideos || nAud > spec.RefAudios {
				v1Err(c, http.StatusBadRequest, 4001,
					fmt.Sprintf("参考素材超限：图 %d/%d 视 %d/%d 音 %d/%d",
						nImg, spec.RefImages, nVid, spec.RefVideos, nAud, spec.RefAudios))
				return nil
			}
		}
		// 挑号：normal + active + 并发未满 + 配额非零；按 last_used_at 轮询，
		// 失败自动换下一个（对齐老 vividai）。满载/限额跳过不占重试位：
		// 真正发起生成才算一次，上限 maxAccountAttempts 次。
		accounts, err := v1.Q.ListDispatchableAccounts(context.Background(), mapping.Provider)
		if err != nil {
			v1Err(c, http.StatusInternalServerError, 5001, "账号池加载失败")
			return nil
		}
		// 文本不消耗 image_gen 额度桶：挑号不看配额、流程不预扣/退还。
		imageCall := kind != "text"
		dispatchable := func(a *store.ProviderAccount) bool {
			if a.RunningCount >= a.Concurrency {
				return false
			}
			if imageCall && a.QuotaRemaining != nil && *a.QuotaRemaining <= 0 {
				return false
			}
			return true
		}
		hasCandidate := false
		for i := range accounts {
			if dispatchable(&accounts[i]) {
				hasCandidate = true
				break
			}
		}
		if !hasCandidate {
			v1Err(c, http.StatusServiceUnavailable, 4029, "暂无可用账号（全部满载/限额/失效）")
			return nil
		}

		// 参考素材：私有桶读出 → RefData 交给 chatgpt 客户端上传
		refs := make([]dto.RefData, 0, len(d.Refs))
		for _, key := range d.Refs {
			if !strings.HasPrefix(key, fmt.Sprintf("%d/refs/", token.ID)) {
				v1Err(c, http.StatusBadRequest, 4001, "参考素材无效")
				return nil
			}
			data, _, err := v1.getBlob(key)
			if err != nil {
				v1Err(c, http.StatusBadRequest, 4001, "参考素材已过期，请重新上传")
				return nil
			}
			refs = append(refs, dto.RefData{Data: data, MIME: mimeOfExt(key[strings.LastIndex(key, ".")+1:]), Key: key})
		}

		jobID := randHex(16)
		c.RequestCtx.Response.Header.SetContentType("application/x-ndjson; charset=utf-8")
		c.RequestCtx.SetStatusCode(http.StatusOK)
		started := time.Now()
		c.RequestCtx.SetBodyStreamWriter(func(w *bufio.Writer) {
			emit := func(v any) bool {
				line, _ := json.Marshal(v)
				if _, err := w.Write(append(line, '\n')); err != nil {
					return false
				}
				return w.Flush() == nil
			}
			fail := func(msg string) {
				emit(map[string]any{"jobId": jobID, "status": "failed", "error": msg})
			}
			emit(map[string]any{"jobId": jobID, "status": "running"})

			// 先落 running 行：进行中的调用在日志页就能看到；完结回写终态。
			tid := token.ID
			logStatus, logErr := "failed", "客户端断流"
			var logAccountID *int64
			upstreamURL := "https://chatgpt.com/backend-api"
			if mapping.Provider == "aistudio" {
				upstreamURL = "https://alkalimakersuite-pa.clients6.google.com"
			}
			if mapping.Provider == "adobe" {
				upstreamURL = "https://firefly-3p.ff.adobe.io"
			}
			logRow, _ := v1.Q.InsertRequestLog(context.Background(), store.InsertRequestLogParams{
				TokenID: &tid, Model: d.Model, Prompt: truncPrompt(d.Prompt), Params: logParams(d),
				Status: "running", ClientIp: &clientIP, UpstreamUrl: upstreamURL,
			})
			defer func() {
				_ = v1.Q.UpdateRequestLog(context.Background(), store.UpdateRequestLogParams{
					ID: logRow, Status: logStatus, Error: logErr, AccountID: logAccountID,
					DurationMs: time.Since(started).Milliseconds(),
				})
			}()

			type outcome struct {
				account *store.ProviderAccount // 最终落账的账号（最后一次尝试的号）
				result  string                 // 最终给调用方的产物地址/文本
				err     error
			}
			done := make(chan outcome, 1)
			// 换号重试（对齐老 vividai job_executor）：每个候选号先占并发位、
			// 预扣额度、再生成；失败退还额度并按错误类别处置账号——
			// ErrAuth→failed 判死、ErrLimited→limited 等巡检恢复、
			// 临时错误直接换下一位；审核/参数类终态错误立即返回。
			go func() {
				bg := context.Background()
				var lastErr error
				var lastAccount *store.ProviderAccount
				// skipped:判死/限额/凭据坏的号不再重试也不占次数（对齐
				// job_executor 的 skippedChannels 语义）。
				skipped := make(map[int64]struct{})
				attemptTimeout := attemptTimeoutImage
				if kind == "video" {
					attemptTimeout = attemptTimeoutVideo
				}
				attempts := 0
			dispatch:
				for round := 0; ; round++ {
					roundAttempts := attempts
					for i := range accounts {
						a := &accounts[i]
						if _, s := skipped[a.ID]; s {
							continue
						}
						if !dispatchable(a) {
							continue // 满载/限额不算重试次数
						}
						if attempts >= maxAccountAttempts {
							break dispatch
						}
						lastAccount = a
						_ = v1.Q.IncrAccountRunning(bg, a.ID)
						// 账号锁定即落到日志行：进行中就能看到当前在试哪个号
						_ = v1.Q.SetRequestLogAccount(bg, store.SetRequestLogAccountParams{AccountID: &a.ID, ID: logRow})
						cred, err := service.DecryptAccount(v1.Cfg.DataSecret, *a)
						if err != nil {
							// 凭据不可用：判死但跳过不占次数
							skipped[a.ID] = struct{}{}
							_ = v1.Q.SetAccountStatus(bg, store.SetAccountStatusParams{Status: "failed", Note: "凭据解密失败", ID: a.ID})
							_ = v1.Q.AccountOutcome(bg, store.AccountOutcomeParams{FailedCount: 1, ID: a.ID})
							lastErr = err
							continue
						}
						attempts++
						attCtx, cancelAtt := context.WithTimeout(bg, attemptTimeout)
						res, retryable, rerr := v1.runAccount(attCtx, c, a, cred, kind, mapping.UpstreamModel, d, refs)
						cancelAtt()
						if rerr == nil {
							_ = v1.Q.AccountOutcome(bg, store.AccountOutcomeParams{SuccessCount: 1, ID: a.ID})
							if imageCall && (a.Provider == "openai" || a.Provider == "adobe") {
								// 成功才扣额度：失败不占配额，文本不动 image_gen 桶
								_, _ = v1.Q.ConsumeAccountQuota(bg, a.ID)
							}
							done <- outcome{account: a, result: res}
							return
						}
						_ = v1.Q.AccountOutcome(bg, store.AccountOutcomeParams{FailedCount: 1, ID: a.ID})
						lastErr = rerr
						// 换号重试的中途失败不落 request_logs(只记终态),
						// 至少打进进程日志,否则池里失败计数无源可查。
						log.Printf("generate attempt failed account=%d(%s) provider=%s model=%s err=%v",
							a.ID, a.Name, a.Provider, mapping.UpstreamModel, rerr)
						timedOut := attCtx.Err() == context.DeadlineExceeded
						switch {
						case errors.Is(rerr, adobe.ErrARPDead), errors.Is(rerr, adobe.ErrSession408):
							// 408 是上游按会话/IP/时段动态拒，不等于号死了。判死会把
							// 只是临时被风控的号全部打光；改成冷却 10 分钟后回池，
							// 本次请求立刻换下一个号。
							skipped[a.ID] = struct{}{}
							attempts--
							next := time.Now().Add(10 * time.Minute).Unix()
							_, _ = v1.Q.SyncAccountQuota(bg, store.SyncAccountQuotaParams{
								QuotaRemaining: a.QuotaRemaining, QuotaResetAt: &next, ID: a.ID, Provider: "adobe",
							})
							_ = v1.Q.SetAccountStatus(bg, store.SetAccountStatusParams{Status: "limited", Note: "ARP 408，冷却 10 分钟后重试", ID: a.ID})
						case errors.Is(rerr, aistudio.ErrAuth):
							// aistudio 401 不直接判死:先协议重放续签 cookie,
							// 换新鲜凭据重试一次;续签失败或重试仍 401 才判死。
							skipped[a.ID] = struct{}{}
							attempts--
							fresh, _, ferr := service.RefreshAIStudioCookies(bg, []byte(cred), "")
							switch {
							case ferr == nil:
								if enc, eerr := service.EncryptKey(v1.Cfg.DataSecret, string(fresh)); eerr == nil {
									_, _ = v1.Q.SetAccountCredential(bg, store.SetAccountCredentialParams{Credential: enc, ID: a.ID, Provider: "aistudio"})
								}
								// 常驻 VM 持有旧 cookie,驱逐后用新凭据重启
								service.AIStudio(v1.Q, v1.Cfg.DataSecret).EvictAccount(a.ID)
								attCtx2, cancelAtt2 := context.WithTimeout(bg, attemptTimeout)
								res2, retryable2, rerr2 := v1.runAccount(attCtx2, c, a, string(fresh), kind, mapping.UpstreamModel, d, refs)
								cancelAtt2()
								if rerr2 == nil {
									_ = v1.Q.AccountOutcome(bg, store.AccountOutcomeParams{SuccessCount: 1, ID: a.ID})
									done <- outcome{account: a, result: res2}
									return
								}
								log.Printf("generate retry after cookie refresh failed account=%d(%s) err=%v", a.ID, a.Name, rerr2)
								if !errors.Is(rerr2, aistudio.ErrAuth) {
									// 续签成功但死于别的错误:不判死,按限额/重试语义换下一位
									lastErr = rerr2
									if cd, ok := aistudio.QuotaCooldownForError(rerr2, time.Now()); ok {
										resetAt := cd.Until.Unix()
										_, _ = v1.Q.MarkAccountLimited(bg, store.MarkAccountLimitedParams{
											QuotaResetAt: &resetAt, Note: cd.Reason,
											ID: a.ID, Provider: "aistudio",
										})
									} else if !retryable2 {
										done <- outcome{account: a, err: rerr2}
										return
									}
									continue
								}
								_ = v1.Q.SetAccountStatus(bg, store.SetAccountStatusParams{Status: "failed", Note: "凭据失效（续签后仍 401）", ID: a.ID})
							case errors.Is(ferr, aistudio.ErrAuth):
								// 续签也被拒 = 凭据真死
								_ = v1.Q.SetAccountStatus(bg, store.SetAccountStatusParams{Status: "failed", Note: "凭据失效（续签 401）", ID: a.ID})
							default:
								// 续签网络类失败,无法断定凭据死——跳过本号但保留 normal
								log.Printf("aistudio cookie refresh failed account=%d(%s) err=%v", a.ID, a.Name, ferr)
								lastErr = rerr
							}
						case errors.Is(rerr, chatgpt.ErrAuth), errors.Is(rerr, adobe.ErrAuth):
							skipped[a.ID] = struct{}{}
							attempts-- // 凭据失效不占换号次数
							_ = v1.Q.SetAccountStatus(bg, store.SetAccountStatusParams{Status: "failed", Note: "凭据失效（401）", ID: a.ID})
						case errors.Is(rerr, chatgpt.ErrLimited):
							skipped[a.ID] = struct{}{}
							attempts-- // 限额不占重试次数
							// reset 时间留空：巡检下一轮探测时拿真实恢复时间
							_, _ = v1.Q.MarkAccountLimited(bg, store.MarkAccountLimitedParams{Note: "上游额度耗尽", ID: a.ID, Provider: a.Provider})
						default:
							if a.Provider == "adobe" {
								switch kind_, resetAt := service.AdobeClassify(rerr); kind_ {
								case "daily":
									// 上游日额度耗尽:次日8点(Asia/Shanghai)恢复,不占次数
									skipped[a.ID] = struct{}{}
									attempts--
									_, _ = v1.Q.MarkAccountLimited(bg, store.MarkAccountLimitedParams{
										QuotaResetAt: &resetAt, Note: "Adobe 日额度已用完，次日8点恢复",
										ID: a.ID, Provider: "adobe",
									})
									continue
								case "fatal":
									done <- outcome{account: a, err: rerr}
									return
								default:
									continue // retry:换号
								}
							}
							if a.Provider == "aistudio" {
								// 限额冷却全覆盖:每日→美西零点;分钟/短期→按上游窗口。
								// 标 limited 挂恢复时间,巡检到点自动复测,不占换号次数。
								if cd, ok := aistudio.QuotaCooldownForError(rerr, time.Now()); ok {
									skipped[a.ID] = struct{}{}
									attempts--
									resetAt := cd.Until.Unix()
									_, _ = v1.Q.MarkAccountLimited(bg, store.MarkAccountLimitedParams{
										QuotaResetAt: &resetAt, Note: cd.Reason,
										ID: a.ID, Provider: "aistudio",
									})
									continue
								}
								if kind_, _ := service.AIStudioClassify(rerr); kind_ == "fatal" {
									done <- outcome{account: a, err: rerr}
									return
								}
								continue // retry:换号
							}
							// 视频超时不重试（重复提交会让上游任务积压互相挤压）；
							// 其余超时/网络/5xx 计入次数换下一个号。
							if kind == "video" && timedOut {
								done <- outcome{account: a, err: errors.New("生成超时或上游暂时不可用，请稍后重试")}
								return
							}
							if timedOut {
								lastErr = errors.New("上游生成超时（10分钟）")
								continue
							}
							if retryable {
								continue
							}
							done <- outcome{account: a, err: rerr}
							return
						}
					}
					// 小号池重走：本轮有可重试错误（attempts 涨了）且次数未满，
					// 等 3s 再走一遍——单号池的瞬时断连不该一次判死。
					if attempts > roundAttempts && attempts < maxAccountAttempts {
						select {
						case <-time.After(3 * time.Second):
						}
						continue
					}
					break
				}
				done <- outcome{account: lastAccount, err: lastErr}
			}()

			var out outcome
			heartbeat := time.NewTicker(25 * time.Second)
			defer heartbeat.Stop()
			for {
				select {
				case out = <-done:
					goto finished
				case <-heartbeat.C:
					if _, err := w.WriteString("\n"); err != nil || w.Flush() != nil {
						return // 断流：放弃写账（客户端会按超时处理）
					}
				}
			}
		finished:
			if out.account != nil {
				aid := out.account.ID
				logAccountID = &aid
			}
			logErr = ""
			if out.err != nil {
				var ue *provider.UserError
				logErr = out.err.Error()
				// 透传真实错误给下游（下游同构实例会把终态帧文案直接给用户），
				// 只对已知类别做用户友好改写；其余截断原样下发。
				msg := truncErrMsg(logErr, 300)
				if msg == "" {
					msg = "上游生成失败"
				}
				switch {
				case errors.Is(out.err, adobe.ErrARPDead), errors.Is(out.err, adobe.ErrSession408):
					msg = "账号 ARP 会话连续被 408，已冷却 10 分钟后重试"
				case errors.Is(out.err, chatgpt.ErrAuth), errors.Is(out.err, adobe.ErrAuth), errors.Is(out.err, aistudio.ErrAuth):
					msg = "账号凭据失效"
				case errors.Is(out.err, chatgpt.ErrLimited), errors.Is(out.err, adobe.ErrQuotaExhausted):
					msg = "账号额度耗尽"
				case errors.Is(out.err, chatgpt.ErrContentPolicy), errors.Is(out.err, adobe.ErrContentRejected):
					msg = "提示词被上游内容审核拒绝"
				case errors.As(out.err, &ue) && ue.Msg != "":
					msg = ue.Msg
				}
				fail(msg)
				return
			}
			logStatus = "succeeded"
			emit(map[string]any{"jobId": jobID, "status": "succeeded", "result": out.result, "creditsCharged": 0})
		})
		return nil
	}
}

// runAccount 实际跑一次转发：image → Generate 出图存桶回签名 URL；
// text → ChatTextStream 收全文存桶。返回给调用方的产物地址 + 是否值得换号。
// 代理只在下单会话生效（Generate/ChatTextStream）；产物下载直连。
func (v1 *V1) runAccount(ctx context.Context, c *fun.RouteCtx, account *store.ProviderAccount, cred, kind, model string, d dto.GenerateDto, refs []dto.RefData) (string, bool, error) {
	proxy, perr := service.ResolveProviderProxy(ctx, v1.Q, account.Provider)
	if perr != nil {
		return "", true, fmt.Errorf("代理提取失败: %w", perr)
	}
	if account.Provider == "aistudio" {
		blobs := make([]aistudio.Blob, 0, len(refs))
		for _, r := range refs {
			blobs = append(blobs, aistudio.Blob{MIME: r.MIME, Data: r.Data})
		}
		var imgCfg *aistudio.ImageConfig
		if kind != "text" {
			imgCfg = &aistudio.ImageConfig{ImageSize: d.Quality}
			if d.Ratio != nil {
				imgCfg.AspectRatio = *d.Ratio
			}
		}
		out, err := service.AIStudio(v1.Q, v1.Cfg.DataSecret).Generate(ctx, aistudio.AccountRuntime{
			ID: account.ID, StorageJSON: []byte(cred), Proxy: proxy,
			WorkDir: service.AIStudioWorkDir(v1.Cfg, account.ID),
		}, model, d.Prompt, kind != "text", blobs, imgCfg)
		if err != nil {
			kind_, _ := service.AIStudioClassify(err)
			return "", kind_ == "retry", err
		}
		if kind == "text" {
			res, serr := v1.storeResult(ctx, c, out.Text, "txt", "text/plain; charset=utf-8")
			return res, false, serr
		}
		for _, media := range out.Media {
			if len(media.Data) == 0 {
				continue
			}
			ext := "png"
			for e, m := range extMime {
				if m == media.MIME {
					ext = e
					break
				}
			}
			res, serr := v1.storeResult(ctx, c, string(media.Data), ext, media.MIME)
			return res, false, serr
		}
		if out.Text != "" {
			res, serr := v1.storeResult(ctx, c, out.Text, "txt", "text/plain; charset=utf-8")
			return res, false, serr
		}
		return "", false, errors.New("上游未返回产物")
	}
	if account.Provider == "adobe" {
		blobs := make([]adobe.Blob, 0, len(refs))
		for _, r := range refs {
			blobs = append(blobs, adobe.Blob{MIME: r.MIME, Data: r.Data})
		}
		ratio := ""
		if d.Ratio != nil {
			ratio = *d.Ratio
		}
		data, mime, err := service.Adobe().Generate(ctx, adobe.AccountRuntime{
			ID: account.ID, Cookie: cred, Proxy: proxy,
			WorkDir: service.AdobeWorkDir(v1.Cfg),
		}, model, d.Prompt, ratio, d.Quality, blobs)
		if err != nil {
			kind_, _ := service.AdobeClassify(err)
			return "", kind_ == "retry", err
		}
		ext := "png"
		for e, m := range extMime {
			if m == mime {
				ext = e
				break
			}
		}
		res, serr := v1.storeResult(ctx, c, string(data), ext, mime)
		return res, false, serr
	}
	p := &chatgpt.Client{}
	switch kind {
	case "text":
		var buf strings.Builder
		messages := []map[string]any{{"role": "user", "content": d.Prompt}}
		_, err := p.ChatTextStream(ctx, cred, proxy, messages, func(delta string) { buf.WriteString(delta) })
		if err != nil {
			retryable := errors.Is(err, chatgpt.ErrTemporaryUpstream) || errors.Is(err, provider.ErrTemporary)
			return "", retryable, err
		}
		res, serr := v1.storeResult(ctx, c, buf.String(), "txt", "text/plain; charset=utf-8")
		return res, false, serr
	default:
		ratio := ""
		if d.Ratio != nil {
			ratio = *d.Ratio
		}
		results, retryable, err := p.Generate(ctx, cred, proxy, model, d.Prompt, ratio, d.Quality, refs)
		if err != nil {
			return "", retryable, err
		}
		for _, r := range results {
			if r.URL == "" {
				continue
			}
			// 下载最多重试 3 次：文件链瞬时 4xx/断流不该直接判死整条生成。
			// 下载脱离生成 budget（对齐老 vividai materialize 独立阶段），
			// 每次单独 3min——生成卡到 deadline 也不该把已出的产物掐死。
			var data []byte
			var mime string
			var derr error
			for try := 0; try < 3; try++ {
				if try > 0 {
					time.Sleep(2 * time.Second)
				}
				dlCtx, dlCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
				data, mime, derr = p.Download(dlCtx, cred, "", r.URL)
				dlCancel()
				if derr == nil {
					break
				}
			}
			if derr != nil {
				// 不能把上游 URL 漏给下游——会话签名链 vivid 侧裸拉必 403，
				// 转存必败。按可重试错误换号。
				return "", true, fmt.Errorf("产物下载失败: %w", derr)
			}
			ext := "png"
			for e, m := range extMime {
				if m == mime {
					ext = e
					break
				}
			}
			res, serr := v1.storeResult(ctx, c, string(data), ext, mime)
			return res, false, serr
		}
		return "", false, errors.New("上游未返回产物")
	}
}

// storeResult 产物写 blobs 表 → 本端 /v1/file/{key} 签名链
// HMAC 短链（vivid 侧直接 fetch，不暴露底层存储地址）。
func (v1 *V1) storeResult(ctx context.Context, c *fun.RouteCtx, content, ext, mime string) (string, error) {
	key := fmt.Sprintf("results/%s.%s", randHex(16), ext)
	if err := v1.putBlob(key, mime, []byte(content)); err != nil {
		return "", err
	}
	return v1.signedURL(c, "GET", "/v1/file/"+key, presignTTL), nil
}

// ---- 工具 ----

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var extMime = map[string]string{
	"png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg", "webp": "image/webp", "gif": "image/gif",
	"mp4": "video/mp4", "mov": "video/quicktime", "webm": "video/webm",
	"mp3": "audio/mpeg", "wav": "audio/wav", "m4a": "audio/x-m4a", "ogg": "audio/ogg",
}

func mimeOfExt(ext string) string {
	if m, ok := extMime[strings.ToLower(ext)]; ok {
		return m
	}
	return "application/octet-stream"
}
