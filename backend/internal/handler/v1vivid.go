package handler

// /v1 vivid 协议面：与 vivid2api/image2api 级联互通的契约。
//
//	POST /v1/generate        生成任务（NDJSON 流式：首帧 jobId，空行心跳，终态签名下载链）
//	POST /v1/uploads         参考素材预签名上传会话
//	PUT  /v1/upload/{key}    HMAC 短链上传（免 Bearer）
//	GET  /v1/file/{key}      HMAC 短链下载（免 Bearer）
//	GET  /v1/balance         404（上游约定：号池无余额概念）
//
// 任务持久化 generation_jobs：断流后凭 jobId 续等；进程重启残留 running
// 由启动清扫判失败（单进程 SQLite，不引入 vivid2api 的 lease 续约）。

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
	"time"
	"unicode/utf8"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/service"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
	"github.com/cyi-cc/proxy2api/backend/internal/util/imageproc"
)

const (
	vividMaxBody      = 4 << 20
	vividUploadMax    = 32 << 20
	vividPresignTTL   = 30 * time.Minute
	vividReplayTTL    = 2 * time.Hour
	vividPollInterval = time.Second
	vividHeartbeat    = 25 * time.Second
	vividMaxWait      = 7200 * time.Second
	vividJobTimeout   = 30 * time.Minute
)

var vividUploadKinds = map[string]string{
	"image": "image/",
	"video": "video/",
	"audio": "audio/",
}

var vividMimeExt = map[string]string{
	"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "image/gif": "gif",
	"video/mp4": "mp4", "video/webm": "webm",
	"audio/mpeg": "mp3", "audio/wav": "wav", "audio/ogg": "ogg",
}

func vividMimeOfExt(ext string) string {
	switch strings.ToLower(ext) {
	case "png":
		return "image/png"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "webp":
		return "image/webp"
	case "gif":
		return "image/gif"
	case "mp4":
		return "video/mp4"
	case "webm":
		return "video/webm"
	case "mp3":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "ogg":
		return "audio/ogg"
	}
	return "application/octet-stream"
}

func vividRandHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// v1Err vivid 错误格式：{error:{code,message}}，code 为数字错误码。
func vividErr(c *fun.RouteCtx, status, code int, msg string) {
	writeJSON(c, status, map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

// RegisterVividRoutes 注册 vivid 协议路由（/v1/models 复用 OpenAI 面注册位，见 v1.go）。
func RegisterVividRoutes(f *fun.Fun, v1 *V1) error {
	routes := []struct {
		method, path string
		h            fun.RouteHandler
	}{
		{"POST", "/v1/generate", vividGenerate(v1)},
		{"POST", "/v1/uploads", vividUploads(v1)},
		{"PUT", "/v1/upload/*", vividUploadPut(v1)},
		{"GET", "/v1/file/*", vividFileGet(v1)},
		{"GET", "/v1/balance", vividBalance(v1)},
	}
	for _, r := range routes {
		if err := f.BindRoute(r.method, r.path, r.h); err != nil {
			return err
		}
	}
	return nil
}

// ---- HMAC 短链：方法+路径+过期签名 ----

func vividRequestOrigin(c *fun.RouteCtx) string {
	uri := c.RequestCtx.URI()
	return string(uri.Scheme()) + "://" + string(uri.Host())
}

func (v1 *V1) vividSign(method, path string, exp int64) string {
	h := hmac.New(sha256.New, []byte(v1.Cfg.DataSecret))
	fmt.Fprintf(h, "%s\n%s\n%d", method, path, exp)
	return hex.EncodeToString(h.Sum(nil))
}

func (v1 *V1) vividSignedURL(origin, method, path string, exp int64) string {
	return fmt.Sprintf("%s%s?exp=%d&sig=%s", origin, path, exp, v1.vividSign(method, path, exp))
}

func (v1 *V1) vividVerifySignedURL(c *fun.RouteCtx, method, path string) bool {
	exp, err := strconv.ParseInt(string(c.RequestCtx.QueryArgs().Peek("exp")), 10, 64)
	sig := string(c.RequestCtx.QueryArgs().Peek("sig"))
	if err != nil || sig == "" || time.Now().Unix() > exp {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(sig), []byte(v1.vividSign(method, path, exp))) == 1
}

// ---- POST /v1/uploads：预签名上传会话 ----

func vividUploads(v1 *V1) fun.RouteHandler {
	return func(c *fun.RouteCtx) error {
		token, status, msg := v1.authenticate(c)
		if token == nil {
			vividErr(c, status, 4011, msg)
			return nil
		}
		if len(c.RequestCtx.PostBody()) > vividMaxBody {
			vividErr(c, http.StatusRequestEntityTooLarge, 4001, "Request body too large")
			return nil
		}
		var d dto.PresignRefDto
		if err := json.Unmarshal(c.RequestCtx.PostBody(), &d); err != nil {
			vividErr(c, http.StatusBadRequest, 4001, "Request body is not valid JSON")
			return nil
		}
		prefix, ok := vividUploadKinds[d.Kind]
		if !ok || !strings.HasPrefix(strings.ToLower(d.Mime), prefix) {
			vividErr(c, http.StatusBadRequest, 4001, "Reference material type or format not supported")
			return nil
		}
		ext := vividMimeExt[strings.ToLower(d.Mime)]
		if ext == "" {
			ext = "bin"
		}
		uuid := vividRandHex(16)
		key := fmt.Sprintf("%d/refs/%s.%s", token.ID, uuid, ext)
		url := v1.vividSignedURL(vividRequestOrigin(c), "PUT", "/v1/upload/"+key, time.Now().Add(vividPresignTTL).Unix())
		writeJSON(c, http.StatusOK, dto.PresignView{
			Uuid:      uuid,
			Key:       key,
			Url:       url,
			ExpiresAt: time.Now().Add(vividPresignTTL).Unix(),
		})
		return nil
	}
}

// ---- PUT /v1/upload/{key}：HMAC 短链上传（免 Bearer）----

func vividUploadPut(v1 *V1) fun.RouteHandler {
	return func(c *fun.RouteCtx) error {
		key := strings.TrimPrefix(string(c.RequestCtx.Path()), "/v1/upload/")
		if key == "" || !v1.vividVerifySignedURL(c, "PUT", "/v1/upload/"+key) {
			vividErr(c, http.StatusForbidden, 4011, "Upload link invalid or expired")
			return nil
		}
		mime := string(c.RequestCtx.Request.Header.ContentType())
		if mime == "" {
			mime = vividMimeOfExt(key[strings.LastIndex(key, ".")+1:])
		}
		body := c.RequestCtx.PostBody()
		if len(body) > vividUploadMax {
			vividErr(c, http.StatusRequestEntityTooLarge, 4001, "File too large")
			return nil
		}
		if err := v1.vividPutBlob(key, mime, body); err != nil {
			vividErr(c, http.StatusInternalServerError, 5001, "Upload failed")
			return nil
		}
		writeJSON(c, http.StatusOK, map[string]any{"ok": true})
		return nil
	}
}

// ---- GET /v1/file/{key}：HMAC 短链下载（免 Bearer）----

func vividFileGet(v1 *V1) fun.RouteHandler {
	return func(c *fun.RouteCtx) error {
		key := strings.TrimPrefix(string(c.RequestCtx.Path()), "/v1/file/")
		if key == "" || !v1.vividVerifySignedURL(c, "GET", "/v1/file/"+key) {
			vividErr(c, http.StatusForbidden, 4011, "Link invalid or expired")
			return nil
		}
		row, err := v1.Q.GetBlob(context.Background(), key)
		if err != nil {
			vividErr(c, http.StatusNotFound, 4004, "File not found")
			return nil
		}
		if row.Mime != "" {
			c.RequestCtx.Response.Header.SetContentType(row.Mime)
		}
		c.RequestCtx.Response.Header.Set("Content-Length", strconv.Itoa(len(row.Data)))
		c.RequestCtx.Response.Header.Set("Cache-Control", "private, max-age=3600")
		_, _ = c.RequestCtx.Write(row.Data)
		return nil
	}
}

// ---- GET /v1/balance：号池上游无余额概念，404 为协议约定 ----

func vividBalance(v1 *V1) fun.RouteHandler {
	return func(c *fun.RouteCtx) error {
		if _, status, msg := v1.authenticate(c); status != http.StatusOK {
			vividErr(c, status, 4011, msg)
			return nil
		}
		vividErr(c, http.StatusNotFound, 4004, "not implemented")
		return nil
	}
}

// ---- blob 落库（SQLite 单写者退避重试）----

func (v1 *V1) vividPutBlob(key, mime string, data []byte) error {
	const attempts = 6
	delay := 200 * time.Millisecond
	var err error
	for attempt := 0; attempt < attempts; attempt++ {
		err = v1.Q.PutBlob(context.Background(), store.PutBlobParams{Key: key, Mime: mime, Data: data})
		if err == nil {
			return nil
		}
		low := strings.ToLower(err.Error())
		if (!strings.Contains(low, "sqlite_busy") && !strings.Contains(low, "database is locked")) || attempt == attempts-1 {
			return err
		}
		time.Sleep(delay)
		if delay < 2*time.Second {
			delay *= 2
		}
	}
	return err
}

// ---- POST /v1/generate ----

func vividGenerate(v1 *V1) fun.RouteHandler {
	return func(c *fun.RouteCtx) error {
		token, status, msg := v1.authenticate(c)
		if token == nil {
			vividErr(c, status, 4011, msg)
			return nil
		}
		body := c.RequestCtx.PostBody()
		if len(body) > vividMaxBody {
			vividErr(c, http.StatusRequestEntityTooLarge, 4001, "Request body too large")
			return nil
		}
		// 先只解 jobId：续等时其余字段无关。
		var resume struct {
			JobID *string `json:"jobId"`
		}
		if err := json.Unmarshal(body, &resume); err != nil {
			vividErr(c, http.StatusBadRequest, 4001, "Request body is not valid JSON")
			return nil
		}
		if resume.JobID != nil && strings.TrimSpace(*resume.JobID) != "" {
			vividResume(v1, c, strings.TrimSpace(*resume.JobID), token.ID)
			return nil
		}

		var d dto.GenerateDto
		if err := json.Unmarshal(body, &d); err != nil {
			vividErr(c, http.StatusBadRequest, 4001, "Request body is not valid JSON")
			return nil
		}
		d.Model = strings.TrimSpace(d.Model)
		d.Prompt = strings.TrimSpace(d.Prompt)
		if d.Model == "" || d.Prompt == "" {
			vividErr(c, http.StatusBadRequest, 4001, "model/prompt must not be empty")
			return nil
		}
		if utf8.RuneCountInString(d.Prompt) > maxPromptRunes {
			vividErr(c, http.StatusBadRequest, 4001, fmt.Sprintf("prompt too long (max %d characters)", maxPromptRunes))
			return nil
		}
		ctx := context.Background()
		model, spec, err := v1.resolveImageModel(ctx, d.Model)
		if err != nil {
			vividErr(c, http.StatusBadRequest, 4001, "Model does not exist or is not enabled")
			return nil
		}
		kind := spec.Kind
		if kind == "" {
			kind = "image"
		}
		if kind != "image" {
			vividErr(c, http.StatusBadRequest, 4001, "Only image generation is supported")
			return nil
		}
		// 参考素材键按扩展名分类计数，不得超规格上限（0 = 不支持该类型）。
		if len(d.Refs) > 0 {
			var nImg, nVid, nAud int64
			for _, key := range d.Refs {
				dot := strings.LastIndex(key, ".")
				mime := ""
				if dot >= 0 {
					mime = vividMimeOfExt(key[dot+1:])
				}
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
				vividErr(c, http.StatusBadRequest, 4001,
					fmt.Sprintf("Reference material over limit: image %d/%d video %d/%d audio %d/%d",
						nImg, spec.RefImages, nVid, spec.RefVideos, nAud, spec.RefAudios))
				return nil
			}
			if len(d.Refs) > imageMaxRefs {
				vividErr(c, http.StatusBadRequest, 4001, fmt.Sprintf("Reference material over limit: max %d", imageMaxRefs))
				return nil
			}
		}
		quality := strings.TrimSpace(d.Quality)
		if quality == "" && len(spec.Qualities) > 0 {
			quality = spec.Qualities[0]
		}
		if quality == "" {
			quality = upstreamQuality
		}
		ratio := ""
		if d.Ratio != nil {
			ratio = strings.TrimSpace(*d.Ratio)
		}

		// 参考素材键 → blob 字节：上传链与生成解耦，键失效即参数错误。
		refs := make([]dto.RefData, 0, len(d.Refs))
		for _, key := range d.Refs {
			row, berr := v1.Q.GetBlob(ctx, key)
			if berr != nil {
				vividErr(c, http.StatusBadRequest, 4001, "Reference material not found or expired")
				return nil
			}
			refs = append(refs, downscaleRef(dto.RefData{Data: row.Data, MIME: row.Mime}))
		}

		// 计费：按张预扣，终态失败退回（与 OpenAI 面同一余额体系）。
		chargeCents := service.BillingPriceCents(v1.Q)
		if chargeCents > 0 {
			ok, cerr := service.ReserveBalance(v1.Q, chargeCents)
			if cerr != nil {
				log.Printf("vivid generate: billing reserve failed: %v", cerr)
				vividErr(c, http.StatusInternalServerError, 5001, "Billing service error")
				return nil
			}
			if !ok {
				vividErr(c, http.StatusTooManyRequests, 4011, "Insufficient balance")
				return nil
			}
		}

		// 任务落库 + 后台执行：执行与连接解耦，断流凭 jobId 续等。
		jobID := vividRandHex(16)
		nowMs := time.Now().UnixMilli()
		if err := v1.Q.CreateGenerationJob(ctx, jobID, token.ID, model.PublicName, nowMs); err != nil {
			if chargeCents > 0 {
				service.RefundBalance(v1.Q, chargeCents)
			}
			log.Printf("vivid generate: create job: %v", err)
			vividErr(c, http.StatusInternalServerError, 5001, "Failed to create generation job")
			return nil
		}
		clientIP := c.RequestCtx.RemoteIP().String()
		params := quality
		if ratio != "" {
			params += " · " + ratio
		}
		if len(refs) > 0 {
			params += fmt.Sprintf(" · 图片%d", len(refs))
		}
		tid := token.ID
		logRow, lerr := v1.Q.InsertRequestLog(ctx, store.InsertRequestLogParams{
			TokenID: &tid, Model: model.PublicName, Prompt: truncPrompt(d.Prompt), Params: params,
			Status: "running", ClientIp: &clientIP, UpstreamUrl: "https://chatgpt.com/backend-api",
		})
		if lerr != nil {
			log.Printf("vivid generate: request log insert failed: %v", lerr)
		}

		go v1.runVividJob(jobID, model, d.Prompt, ratio, quality, refs, chargeCents, logRow)

		origin := vividRequestOrigin(c)
		vividStream(v1, c, jobID, token.ID, vividFrame{JobID: jobID, Status: "running"}, origin)
		return nil
	}
}

// runVividJob 后台执行：生成+产物落 blob+终态落库，断流不影响执行。
func (v1 *V1) runVividJob(jobID string, model store.Model, prompt, ratio, quality string, refs []dto.RefData, chargeCents, logRow int64) {
	ctx, cancel := context.WithTimeout(context.Background(), vividJobTimeout)
	defer cancel()
	started := time.Now()
	logStatus, logErr := "failed", ""
	var logAccountID *int64

	finish := func(blobKey *string, failure string) {
		status := "succeeded"
		if failure != "" {
			status = "failed"
		}
		if err := v1.Q.CompleteGenerationJob(context.Background(), jobID, status, nil, blobKey, failure, vividReplayTTL); err != nil {
			log.Printf("vivid job %s: complete: %v", jobID, err)
		}
		if failure != "" && chargeCents > 0 {
			service.RefundBalance(v1.Q, chargeCents)
		}
		v1LogMu.Lock()
		defer v1LogMu.Unlock()
		if uerr := v1.Q.UpdateRequestLog(context.Background(), store.UpdateRequestLogParams{
			ID: logRow, Status: logStatus, Error: logErr, AccountID: logAccountID,
			DurationMs: time.Since(started).Milliseconds(),
		}); uerr != nil {
			log.Printf("vivid job %s: request log update failed: %v", jobID, uerr)
		}
		service.CountRequestResult(v1.Q, started.UTC().Format("2006-01-02"), logStatus == "succeeded")
	}

	var blobKey *string
	var failure string
	func() {
		res, account, gerr := v1.generateImageOnce(ctx, model, prompt, ratio, quality, refs)
		if account != nil {
			aid := account.ID
			logAccountID = &aid
		}
		if gerr != nil {
			failure = truncErrMsg(gerr.Error(), 300)
			return
		}
		// 产物落地成字节：内联数据直接用；URL 走带凭据下载+重编码 PNG。
		// 复用 postproc 闸门防内存打爆。
		var out []byte
		var mime string
		postprocAcquire()
		func() {
			defer postprocInflight.Add(-1)
			if len(res.Data) > 0 {
				img, _, derr := imageproc.Decode(res.Data)
				res.Data = nil
				if derr != nil {
					failure = "产物解码失败"
					return
				}
				enc, _, perr := processDecoded(img, nil, nil, 0, 0, false, "png")
				if perr != nil {
					failure = "产物处理失败"
					return
				}
				out, mime = enc, "image/png"
				return
			}
			img, derr := v1.downloadResultImage(ctx, account, res.URL)
			if derr != nil {
				failure = truncErrMsg(fmt.Sprintf("产物下载失败: %v", derr), 300)
				return
			}
			enc, _, perr := processDecoded(img, nil, nil, 0, 0, false, "png")
			if perr != nil {
				failure = "产物处理失败"
				return
			}
			out, mime = enc, "image/png"
		}()
		if failure != "" || len(out) == 0 {
			if failure == "" {
				failure = "产物处理失败"
			}
			return
		}
		key := fmt.Sprintf("%d/out/%s.png", model.ID, vividRandHex(16))
		if err := v1.vividPutBlob(key, mime, out); err != nil {
			log.Printf("vivid job %s: put blob: %v", jobID, err)
			failure = "产物存储失败"
			return
		}
		blobKey = &key
	}()
	if failure == "" && blobKey != nil {
		logStatus = "succeeded"
	} else {
		logErr = failure
	}
	finish(blobKey, failure)
}

// ---- NDJSON 流式帧与续等 ----

type vividFrame struct {
	JobID          string  `json:"jobId"`
	Status         string  `json:"status"`
	Result         *string `json:"result,omitempty"`
	Error          string  `json:"error,omitempty"`
	CreditsCharged *int    `json:"creditsCharged,omitempty"`
}

func (v1 *V1) vividFrameFor(job store.GenerationJob, origin string) vividFrame {
	frame := vividFrame{JobID: job.ID, Status: job.Status, Error: job.Error}
	if job.Status != "succeeded" {
		return frame
	}
	result := ""
	if job.ResultText != nil {
		result = *job.ResultText
	}
	if job.BlobKey != nil {
		exp := time.Now().Add(vividPresignTTL).Unix()
		result = v1.vividSignedURL(origin, "GET", "/v1/file/"+*job.BlobKey, exp)
	}
	credits := 0
	frame.Result, frame.CreditsCharged = &result, &credits
	return frame
}

func vividResume(v1 *V1, c *fun.RouteCtx, id string, tokenID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	job, err := v1.Q.GetGenerationJob(ctx, id, tokenID)
	origin := vividRequestOrigin(c)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		vividErr(c, http.StatusNotFound, 4004, "Generation job not found")
	case err != nil:
		log.Printf("vivid generate: load job: %v", err)
		vividErr(c, http.StatusInternalServerError, 5001, "Failed to load generation job")
	default:
		vividStream(v1, c, job.ID, tokenID, v1.vividFrameFor(job, origin), origin)
	}
}

func vividWaitSeconds(header string) time.Duration {
	sec, err := strconv.ParseInt(strings.TrimSpace(header), 10, 64)
	if err != nil || sec <= 0 {
		return vividMaxWait
	}
	return time.Duration(min(sec, int64(vividMaxWait/time.Second))) * time.Second
}

func vividStream(v1 *V1, c *fun.RouteCtx, id string, tokenID int64, first vividFrame, origin string) {
	wait := vividWaitSeconds(string(c.RequestCtx.Request.Header.Peek("X-Wait-Seconds")))
	c.RequestCtx.Response.Header.SetContentType("application/x-ndjson; charset=utf-8")
	c.RequestCtx.Response.Header.Set("Cache-Control", "no-cache, no-transform")
	c.RequestCtx.Response.Header.Set("X-Accel-Buffering", "no")
	c.RequestCtx.SetStatusCode(http.StatusOK)
	c.RequestCtx.SetBodyStreamWriter(func(w *bufio.Writer) {
		vividWatch(v1, w, id, tokenID, first, origin, wait)
	})
}

func vividWatch(v1 *V1, w *bufio.Writer, id string, tokenID int64, first vividFrame, origin string, wait time.Duration) {
	emit := func(frame vividFrame) bool {
		line, _ := json.Marshal(frame)
		_, err := w.Write(append(line, '\n'))
		return err == nil && w.Flush() == nil
	}
	if !emit(first) || first.Status != "running" {
		return
	}
	watch, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	poll := time.NewTicker(vividPollInterval)
	defer poll.Stop()
	heartbeat := time.NewTicker(vividHeartbeat)
	defer heartbeat.Stop()
	for {
		ctx, stop := context.WithTimeout(watch, 5*time.Second)
		job, err := v1.Q.GetGenerationJob(ctx, id, tokenID)
		if err == nil && job.Status != "running" {
			frame := v1.vividFrameFor(job, origin)
			stop()
			emit(frame)
			return
		}
		stop()
		if errors.Is(err, sql.ErrNoRows) {
			return
		}
		select {
		case <-watch.Done():
			// 等待预算耗尽回快照帧：不是任务失败，客户端可继续续等。
			emit(first)
			return
		case <-poll.C:
		case <-heartbeat.C:
			if _, err := w.WriteString("\n"); err != nil || w.Flush() != nil {
				return
			}
		}
	}
}
