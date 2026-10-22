package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/vivid2api/backend/internal/dto"
	"github.com/cyi-cc/vivid2api/backend/internal/provider"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/adobe"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/aistudio"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/chatgpt"
	"github.com/cyi-cc/vivid2api/backend/internal/store"
)

// Test 模型后台试跑：与 /v1/generate 同一套调度（轮询挑号 + 并发位 +
// 最多 3 号换号重试 + ErrAuth/ErrLimited 落状态 + 图像成功消额度），
// 区别在于不写 request_logs、不计 success/failed 计数——纯试跑不留账。
func (s *ModelSvc) Test(d dto.ModelTestDto) (dto.ModelTestView, error) {
	ctx := context.Background()
	prompt := strings.TrimSpace(d.Prompt)
	if prompt == "" {
		return dto.ModelTestView{}, fun.Error(4001, "提示词不能为空")
	}
	if utf8.RuneCountInString(prompt) > 5000 {
		return dto.ModelTestView{}, fun.Error(4001, "prompt 超长（上限 5000 字符）")
	}
	models, err := s.DB.Q.ListModels(ctx)
	if err != nil {
		return dto.ModelTestView{}, err
	}
	var m *store.Model
	for i := range models {
		if models[i].ID == d.Id {
			m = &models[i]
			break
		}
	}
	if m == nil {
		return dto.ModelTestView{}, fun.Error(4001, "模型不存在")
	}
	var spec dto.ChannelModelSpec
	if m.Spec != "" {
		_ = json.Unmarshal([]byte(m.Spec), &spec)
	}
	kind := spec.Kind
	if kind == "" {
		kind = "image"
	}
	quality := ""
	if len(spec.Qualities) > 0 {
		quality = spec.Qualities[0]
	}
	accounts, err := s.DB.Q.ListDispatchableAccounts(ctx, m.Provider)
	if err != nil {
		return dto.ModelTestView{}, err
	}
	imageCall := kind != "text"
	candidates := make([]store.ProviderAccount, 0, 3)
	for _, a := range accounts {
		if a.RunningCount >= a.Concurrency {
			continue
		}
		if imageCall && a.QuotaRemaining != nil && *a.QuotaRemaining <= 0 {
			continue
		}
		candidates = append(candidates, a)
		if len(candidates) == 3 {
			break
		}
	}
	if len(candidates) == 0 {
		return dto.ModelTestView{}, fun.Error(4029, "暂无可用账号（全部满载/限额/失效）")
	}

	proxy, perr := ResolveProviderProxy(ctx, s.DB.Q, m.Provider)
	if perr != nil {
		return dto.ModelTestView{}, fun.Error(5001, "代理提取失败："+perr.Error())
	}
	started := time.Now()
	var lastErr error
	for i := range candidates {
		a := &candidates[i]
		_ = s.DB.Q.IncrAccountRunning(ctx, a.ID)
		cred, err := DecryptAccount(s.Cfg.DataSecret, *a)
		if err != nil {
			_ = s.DB.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "failed", Note: "凭据解密失败", ID: a.ID})
			_ = s.DB.Q.AccountOutcome(ctx, store.AccountOutcomeParams{ID: a.ID})
			lastErr = err
			continue
		}
		res, retryable, rerr := s.testRun(ctx, a.ID, m.Provider, cred, kind, m.UpstreamModel, prompt, quality, proxy)
		_ = s.DB.Q.AccountOutcome(ctx, store.AccountOutcomeParams{ID: a.ID})
		if rerr == nil {
			if imageCall {
				// 测试是真打上游：图像成功照样消额度，只不计日志/成败数
				_, _ = s.DB.Q.ConsumeAccountQuota(ctx, a.ID)
			}
			return dto.ModelTestView{
				Kind: kind, Result: res, Account: a.Name,
				DurationMs: time.Since(started).Milliseconds(),
			}, nil
		}
		lastErr = rerr
		switch {
		case errors.Is(rerr, adobe.ErrARPDead), errors.Is(rerr, adobe.ErrSession408):
			// 408 是上游动态风控，不是号死了：冷却 10 分钟后回池，别判死。
			resetAt := time.Now().Add(10 * time.Minute).Unix()
			_, _ = s.DB.Q.MarkAccountLimited(ctx, store.MarkAccountLimitedParams{
				QuotaResetAt: &resetAt, Note: "ARP 408，冷却 10 分钟后重试", ID: a.ID, Provider: "adobe"})
		case errors.Is(rerr, chatgpt.ErrAuth), errors.Is(rerr, adobe.ErrAuth):
			_ = s.DB.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "failed", Note: "凭据失效（401）", ID: a.ID})
		case errors.Is(rerr, adobe.ErrQuotaExhausted):
			resetAt := NextAdobeReset().Unix()
			_, _ = s.DB.Q.MarkAccountLimited(ctx, store.MarkAccountLimitedParams{
				QuotaResetAt: &resetAt, Note: "Adobe 日额度已用完，次日8点恢复", ID: a.ID, Provider: "adobe"})
		case errors.Is(rerr, chatgpt.ErrLimited):
			_, _ = s.DB.Q.MarkAccountLimited(ctx, store.MarkAccountLimitedParams{Note: "上游额度耗尽", ID: a.ID, Provider: "openai"})
		case errors.Is(rerr, aistudio.ErrAuth):
			_ = s.DB.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "failed", Note: "凭据失效（401）", ID: a.ID})
		case aistudioQuota(rerr):
			// aistudio 限额:每日→美西零点,分钟/短期→上游窗口;标 limited 等巡检恢复
			cd, _ := aistudio.QuotaCooldownForError(rerr, time.Now())
			resetAt := cd.Until.Unix()
			_, _ = s.DB.Q.MarkAccountLimited(ctx, store.MarkAccountLimitedParams{
				QuotaResetAt: &resetAt, Note: cd.Reason, ID: a.ID, Provider: "aistudio"})
		case retryable:
		default:
			return dto.ModelTestView{}, fun.Error(5001, testErrMsg(rerr))
		}
	}
	return dto.ModelTestView{}, fun.Error(5001,
		fmt.Sprintf("连续更换 %d 个账号仍未成功：%s", len(candidates), testErrMsg(lastErr)))
}

// testRun 单号试跑：text 收全文直返，image 下载产物入本地存储换签名地址。
// 代理只在下单会话生效，下载直连。
func (s *ModelSvc) testRun(ctx context.Context, accountID int64, prov, cred, kind, model, prompt, quality, proxy string) (string, bool, error) {
	if prov == "adobe" {
		data, mime, err := Adobe().Generate(ctx, adobe.AccountRuntime{
			ID: accountID, Cookie: cred, Proxy: proxy,
			WorkDir: AdobeWorkDir(s.Cfg),
		}, model, prompt, "", quality, nil)
		if err != nil {
			return "", adobeRetryable(err), err
		}
		ext := map[string]string{
			"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "image/gif": "gif",
		}[mime]
		if ext == "" {
			ext = "png"
		}
		key := fmt.Sprintf("results/test-%s.%s", randHex(16), ext)
		if serr := s.putTestBlob(ctx, key, mime, data); serr != nil {
			return "", false, serr
		}
		return s.signTestFileURL("GET", "/v1/file/"+key), false, nil
	}
	if prov == "aistudio" {
		var imgCfg *aistudio.ImageConfig
		if kind != "text" {
			imgCfg = &aistudio.ImageConfig{ImageSize: quality}
		}
		out, err := AIStudio(s.DB.Q, s.Cfg.DataSecret).Generate(ctx, aistudio.AccountRuntime{
			ID: accountID, StorageJSON: []byte(cred), Proxy: proxy,
			WorkDir: AIStudioWorkDir(s.Cfg, accountID),
		}, model, prompt, kind != "text", nil, imgCfg)
		if err != nil {
			return "", aistudioRetryable(err), err
		}
		if kind == "text" {
			return out.Text, false, nil
		}
		for _, media := range out.Media {
			if len(media.Data) == 0 {
				continue
			}
			ext := map[string]string{
				"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "image/gif": "gif",
			}[media.MIME]
			if ext == "" {
				ext = "png"
			}
			key := fmt.Sprintf("results/test-%s.%s", randHex(16), ext)
			if serr := s.putTestBlob(ctx, key, media.MIME, media.Data); serr != nil {
				return "", false, serr
			}
			return s.signTestFileURL("GET", "/v1/file/"+key), false, nil
		}
		if out.Text != "" {
			return out.Text, false, nil
		}
		return "", false, errors.New("上游未返回产物")
	}
	p := &chatgpt.Client{}
	if kind == "text" {
		var buf strings.Builder
		messages := []map[string]any{{"role": "user", "content": prompt}}
		_, err := p.ChatTextStream(ctx, cred, proxy, messages, func(delta string) { buf.WriteString(delta) })
		if err != nil {
			return "", errors.Is(err, chatgpt.ErrTemporaryUpstream) || errors.Is(err, provider.ErrTemporary), err
		}
		return buf.String(), false, nil
	}
	results, retryable, err := p.Generate(ctx, cred, proxy, model, prompt, "", quality, nil)
	if err != nil {
		return "", retryable, err
	}
	for _, r := range results {
		if r.URL == "" {
			continue
		}
		data, mime, derr := p.Download(ctx, cred, "", r.URL)
		if derr != nil {
			return r.URL, false, nil // 下载失败回退上游 URL
		}
		ext := map[string]string{
			"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "image/gif": "gif",
		}[mime]
		if ext == "" {
			ext = "png"
		}
		key := fmt.Sprintf("results/test-%s.%s", randHex(16), ext)
		if serr := s.putTestBlob(ctx, key, mime, data); serr != nil {
			return "", false, serr
		}
		return s.signTestFileURL("GET", "/v1/file/"+key), false, nil
	}
	return "", false, errors.New("上游未返回产物")
}

func (s *ModelSvc) putTestBlob(ctx context.Context, key, mime string, data []byte) error {
	return s.DB.Q.PutBlob(ctx, store.PutBlobParams{Key: key, Mime: mime, Data: data})
}

// signTestFileURL 与 /v1 同一套 HMAC 短链，返回相对路径（前端同源可直连）。
func (s *ModelSvc) signTestFileURL(method, path string) string {
	exp := time.Now().Add(30 * time.Minute).Unix()
	h := hmac.New(sha256.New, []byte(s.Cfg.DataSecret))
	fmt.Fprintf(h, "%s\n%s\n%d", method, path, exp)
	return fmt.Sprintf("%s?exp=%d&sig=%s", path, exp, hex.EncodeToString(h.Sum(nil)))
}

func testErrMsg(err error) string {
	var ue *provider.UserError
	switch {
	case errors.Is(err, adobe.ErrARPDead):
		return "账号ARP会话连续被408，已判死"
	case errors.Is(err, chatgpt.ErrAuth), errors.Is(err, adobe.ErrAuth):
		return "账号凭据失效"
	case errors.Is(err, chatgpt.ErrLimited), errors.Is(err, adobe.ErrQuotaExhausted):
		return "账号额度耗尽"
	case errors.Is(err, chatgpt.ErrContentPolicy), errors.Is(err, adobe.ErrContentRejected):
		return "提示词被上游内容审核拒绝"
	case errors.As(err, &ue) && ue.Msg != "":
		return ue.Msg
	}
	return "上游生成失败：" + err.Error()
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
