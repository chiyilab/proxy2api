package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/provider"
	"github.com/cyi-cc/proxy2api/backend/internal/provider/chatgpt"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// Test 模型后台试跑：与 /v1/images/* 同一套调度（轮询挑号 + 并发位 +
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
		if int64(Running(a.ID)) >= a.Concurrency {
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
		IncrRunning(a.ID)
		cred, err := DecryptAccount(s.Cfg.DataSecret, *a)
		if err != nil {
			DecrRunning(a.ID)
			_ = s.DB.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "failed", Note: "凭据解密失败", ID: a.ID})
			_ = s.DB.Q.AccountOutcome(ctx, store.AccountOutcomeParams{ID: a.ID})
			lastErr = err
			continue
		}
		res, retryable, rerr := s.testRun(ctx, a.ID, cred, kind, m.UpstreamModel, prompt, quality, proxy)
		DecrRunning(a.ID)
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
		case errors.Is(rerr, chatgpt.ErrAuth), errors.Is(rerr, chatgpt.ErrLimited):
			_ = s.DB.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "failed", Note: "凭据失效（401）", ID: a.ID})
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
func (s *ModelSvc) testRun(ctx context.Context, accountID int64, cred, kind, model, prompt, quality, proxy string) (string, bool, error) {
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
			return r.URL, false, nil // 下载失败回退上游 URL（仅后台试跑展示）
		}
		if mime == "" {
			mime = http.DetectContentType(data)
		}
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), false, nil
	}
	return "", false, errors.New("上游未返回产物")
}

func testErrMsg(err error) string {
	var ue *provider.UserError
	switch {
	case errors.Is(err, chatgpt.ErrAuth):
		return "账号凭据失效"
	case errors.Is(err, chatgpt.ErrLimited):
		return "账号额度耗尽"
	case errors.Is(err, chatgpt.ErrContentPolicy):
		return "提示词被上游内容审核拒绝"
	case errors.As(err, &ue) && ue.Msg != "":
		return ue.Msg
	}
	return "上游生成失败：" + err.Error()
}
