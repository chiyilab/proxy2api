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
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/vivid2api/backend/internal/config"
	"github.com/cyi-cc/vivid2api/backend/internal/dto"
	"github.com/cyi-cc/vivid2api/backend/internal/platform"
	"github.com/cyi-cc/vivid2api/backend/internal/provider"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/chatgpt"
	"github.com/cyi-cc/vivid2api/backend/internal/service"
	"github.com/cyi-cc/vivid2api/backend/internal/store"
)

// /v1 协议面（号池对 vividai 渠道暴露的标准上游契约）：
//
//	POST /v1/uploads   参考素材预签名（RustFS 私有桶 PUT 直传）
//	GET  /v1/models    可售模型：映射 public_name + 上游规格
//	GET  /v1/balance   池余额：全部启用渠道上游余额之和
//	POST /v1/generate  生成：选号 → refs 重传 → NDJSON 流转发
//
// 鉴权：Authorization: Bearer <令牌明文>，库内只存 sha256。

const (
	v1MaxBody            = 1 << 20
	v1CacheTTL           = 60 * time.Second
	presignTTL           = 30 * time.Minute
	upstreamQueryTimeout = 5 * time.Second
)

type V1 struct {
	Q      *store.Queries
	RustFS *platform.RustFS
	Up     *service.UpstreamClient
	Cfg    *config.Config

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

// authenticate Bearer 令牌 → tokens 行：sha256 比对 + 启用 + 未过期 + 额度余量。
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
		// 不走 RustFS 预签名直传（RustFS 不对外暴露）：签发本端
		// PUT /v1/upload/{key} 的 HMAC 短链，由服务端转发进私有桶。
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

// ---- 本地对象存取：RustFS 可用走私有桶，否则落 blobs 表 ----

func (v1 *V1) putBlob(key, mime string, data []byte) error {
	if v1.RustFS != nil && v1.RustFS.Available() {
		_, err := v1.RustFS.UploadObject(v1.RustFS.PrivateBucket, key, data, mime)
		return err
	}
	return v1.Q.PutBlob(context.Background(), store.PutBlobParams{Key: key, Mime: mime, Data: data})
}

func (v1 *V1) getBlob(key string) ([]byte, string, error) {
	if v1.RustFS != nil && v1.RustFS.Available() {
		obj, err := v1.RustFS.GetObject(v1.RustFS.PrivateBucket, key, "")
		if err != nil {
			return nil, "", err
		}
		defer obj.Body.Close() //nolint:errcheck
		data, err := io.ReadAll(obj.Body)
		return data, obj.ContentType, err
	}
	row, err := v1.Q.GetBlob(context.Background(), key)
	if err != nil {
		return nil, "", err
	}
	return row.Data, row.Mime, nil
}

// ---- HMAC 短链：方法+路径+过期签名，RustFS 不出网 ----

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
	h := hmac.New(sha256.New, []byte(v1.Cfg.JWTSecret))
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

// 池余额 = 全部启用渠道上游余额之和：每次请求实时并发拉取
// （无缓存——余额是实时契约），单渠道失败跳过，聚合仍返回。
func v1Balance(v1 *V1) func(*fun.RouteCtx) error {
	return func(c *fun.RouteCtx) error {
		if _, status, msg := v1.authenticate(c); status != http.StatusOK {
			v1Err(c, status, 4011, msg)
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), upstreamQueryTimeout)
		defer cancel()
		// 池余额 = 全部可调度账号剩余配额之和（探测时已写库，不实时打上游）
		total, err := v1.Q.SumAccountQuota(ctx)
		if err != nil {
			v1Err(c, http.StatusInternalServerError, 5001, "余额加载失败")
			return nil
		}
		var balance int64
		if f, ok := total.(float64); ok {
			balance = int64(f)
		} else if i, ok := total.(int64); ok {
			balance = i
		}
		v1JSON(c, http.StatusOK, map[string]int64{"balance": balance})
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
		// 挑号：normal + active + 并发未满 + 配额非零；权重小的优先，同权重取占用率最低
		accounts, err := v1.Q.ListDispatchableAccounts(context.Background(), "openai")
		if err != nil {
			v1Err(c, http.StatusInternalServerError, 5001, "账号池加载失败")
			return nil
		}
		var account *store.ProviderAccount
		bestRatio := 2.0
		for i := range accounts {
			a := accounts[i]
			if a.RunningCount >= a.Concurrency {
				continue
			}
			if a.QuotaRemaining != nil && *a.QuotaRemaining <= 0 {
				continue
			}
			ratio := float64(a.RunningCount) / float64(max(a.Concurrency, 1))
			if account == nil || a.Weight < account.Weight || (a.Weight == account.Weight && ratio < bestRatio) {
				cp := a
				account = &cp
				bestRatio = ratio
			}
		}
		if account == nil {
			v1Err(c, http.StatusServiceUnavailable, 4029, "暂无可用账号（全部满载/限额/失效）")
			return nil
		}
		cred, err := service.DecryptAccount(v1.Cfg.JWTSecret, *account)
		if err != nil {
			v1Err(c, http.StatusInternalServerError, 5001, "账号凭据不可用")
			return nil
		}
		_ = v1.Q.IncrAccountRunning(context.Background(), account.ID)

		// 参考素材：私有桶读出 → RefData 交给 chatgpt 客户端上传
		refs := make([]dto.RefData, 0, len(d.Refs))
		for _, key := range d.Refs {
			if !strings.HasPrefix(key, fmt.Sprintf("%d/refs/", token.ID)) {
				_ = v1.Q.AccountOutcome(context.Background(), store.AccountOutcomeParams{SuccessCount: 0, FailedCount: 1, ID: account.ID})
				v1Err(c, http.StatusBadRequest, 4001, "参考素材无效")
				return nil
			}
			data, _, err := v1.getBlob(key)
			if err != nil {
				_ = v1.Q.AccountOutcome(context.Background(), store.AccountOutcomeParams{SuccessCount: 0, FailedCount: 1, ID: account.ID})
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

			type outcome struct {
				result string // 最终给调用方的产物地址/文本
				err    error
			}
			done := make(chan outcome, 1)
			go func() {
				res, err := v1.runAccount(context.Background(), c, account, cred, kind, mapping.UpstreamModel, d, refs)
				done <- outcome{result: res, err: err}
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
			logStatus, logErr := "failed", ""
			successCount, failedCount := int64(0), int64(1)
			defer func() {
				tid := token.ID
				aid := account.ID
				_ = v1.Q.AccountOutcome(context.Background(), store.AccountOutcomeParams{SuccessCount: successCount, FailedCount: failedCount, ID: aid})
				_, _ = v1.Q.InsertRequestLog(context.Background(), store.InsertRequestLogParams{
					TokenID: &tid, AccountID: &aid, Model: d.Model,
					DurationMs: time.Since(started).Milliseconds(),
					Status:     logStatus, ClientIp: &clientIP, UpstreamUrl: "https://chatgpt.com/backend-api",
					Error: logErr,
				})
			}()
			if out.err != nil {
				// 账号处置：鉴权→failed 号死；限额→limited 等恢复；审核/参数→只挂本次
				var ue *provider.UserError
				msg := "上游生成失败"
				logErr = out.err.Error()
				if errors.Is(out.err, chatgpt.ErrAuth) {
					_ = v1.Q.SetAccountStatus(context.Background(), store.SetAccountStatusParams{Status: "failed", Note: "凭据失效（401）", ID: account.ID})
					msg = "账号凭据失效"
				} else if errors.Is(out.err, chatgpt.ErrLimited) {
					_ = v1.Q.SetAccountStatus(context.Background(), store.SetAccountStatusParams{Status: "limited", Note: "上游额度耗尽", ID: account.ID})
					msg = "账号额度耗尽"
				} else if errors.Is(out.err, chatgpt.ErrContentPolicy) {
					msg = "提示词被上游内容审核拒绝"
				} else if errors.As(out.err, &ue) && ue.Msg != "" {
					msg = ue.Msg
				}
				fail(msg)
				return
			}
			logStatus = "succeeded"
			successCount, failedCount = 1, 0
			emit(map[string]any{"jobId": jobID, "status": "succeeded", "result": out.result, "creditsCharged": 0})
		})
		return nil
	}
}

// runAccount 实际跑一次转发：image → Generate 出图存桶回签名 URL；
// text → ChatTextStream 收全文存桶。返回给调用方的产物地址。
func (v1 *V1) runAccount(ctx context.Context, c *fun.RouteCtx, account *store.ProviderAccount, cred, kind, model string, d dto.GenerateDto, refs []dto.RefData) (string, error) {
	p := &chatgpt.Client{}
	switch kind {
	case "text":
		var buf strings.Builder
		messages := []map[string]any{{"role": "user", "content": d.Prompt}}
		_, err := p.ChatTextStream(ctx, cred, v1.Cfg.UpstreamProxy, messages, func(delta string) { buf.WriteString(delta) })
		if err != nil {
			return "", err
		}
		return v1.storeResult(ctx, c, buf.String(), "txt", "text/plain; charset=utf-8")
	default:
		ratio := ""
		if d.Ratio != nil {
			ratio = *d.Ratio
		}
		results, _, err := p.Generate(ctx, cred, v1.Cfg.UpstreamProxy, model, d.Prompt, ratio, d.Quality, refs)
		if err != nil {
			return "", err
		}
		for _, r := range results {
			if r.URL == "" {
				continue
			}
			if data, mime, derr := p.Download(ctx, cred, v1.Cfg.UpstreamProxy, r.URL); derr == nil {
				ext := "png"
				for e, m := range extMime {
					if m == mime {
						ext = e
						break
					}
				}
				return v1.storeResult(ctx, c, string(data), ext, mime)
			}
			return r.URL, nil // 下载失败回退上游 URL（仍由 vivid 侧代理拉取）
		}
		return "", errors.New("上游未返回产物")
	}
}

// storeResult 产物写存储（RustFS 或本地 blobs 表）→ 本端 /v1/file/{key}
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
