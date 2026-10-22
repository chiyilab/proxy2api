package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/vivid2api/backend/internal/config"
	"github.com/cyi-cc/vivid2api/backend/internal/dto"
	"github.com/cyi-cc/vivid2api/backend/internal/platform"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/aistudio"
	"github.com/cyi-cc/vivid2api/backend/internal/provider/chatgpt"
	"github.com/cyi-cc/vivid2api/backend/internal/store"
)

// ---- 凭据识别（与前端 AccountsView 的规则逐条对齐；号池只收 OpenAI）----

func b64urlSeg(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

func isJWTShape(tok string) bool {
	parts := strings.Split(strings.TrimSpace(tok), ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, c := range p {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	header, err := b64urlSeg(parts[0])
	if err != nil {
		return false
	}
	var h map[string]any
	return json.Unmarshal(header, &h) == nil && h["alg"] != nil
}

func jwtClaims(tok string) map[string]any {
	parts := strings.Split(strings.TrimSpace(tok), ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := b64urlSeg(parts[1])
	if err != nil {
		return nil
	}
	var c map[string]any
	if json.Unmarshal(payload, &c) != nil {
		return nil
	}
	return c
}

// recognize 返回 (凭据原文, 账号名, 是否有效)。
// openai: ChatGPT access token JWT;aistudio: Google cookie 头串 → storage state JSON。
// adobe: Adobe cookie 头串(必须带 ims_sid,否则只能铸匿名 token)。
func recognize(provider, line string) (cred, name string, ok bool) {
	line = strings.TrimSpace(line)
	if provider == "adobe" {
		// email----password----msclient----msrefresh:邮箱密码+susi 登录(可选 MFA)
		if parts := strings.Split(line, "----"); len(parts) >= 2 && strings.Contains(parts[0], "@") {
			for i := range parts {
				parts[i] = strings.TrimSpace(parts[i])
			}
			if len(parts) == 2 {
				parts = append(parts, "", "")
			}
			if len(parts) != 4 {
				return "", "", false
			}
			cred = "susi|" + strings.Join(parts, "|")
			sum := sha256.Sum256([]byte(cred))
			return cred, fmt.Sprintf("adobe-%s", hex.EncodeToString(sum[:])[:8]), true
		}
		if strings.HasPrefix(strings.ToLower(line), "cookie:") {
			line = strings.TrimSpace(line[len("cookie:"):])
		}
		if strings.HasPrefix(line, "susi|") {
			parts := strings.Split(line, "|")
			if len(parts) < 5 {
				return "", "", false
			}
			sum := sha256.Sum256([]byte(line))
			return line, fmt.Sprintf("adobe-%s", hex.EncodeToString(sum[:])[:8]), true
		}
		if !strings.Contains(line, "ims_sid=") {
			return "", "", false
		}
		sum := sha256.Sum256([]byte(line))
		return line, fmt.Sprintf("adobe-%s", hex.EncodeToString(sum[:])[:8]), true
	}
	if provider == "aistudio" {
		if !strings.Contains(line, "SAPISID=") && !strings.Contains(line, "__Secure-1PAPISID=") {
			return "", "", false
		}
		state, err := aistudio.StorageStateFromCookieHeader(line)
		if err != nil {
			return "", "", false
		}
		sum := sha256.Sum256(state)
		return string(state), fmt.Sprintf("aistudio-%s", hex.EncodeToString(sum[:])[:8]), true
	}
	if provider != "openai" {
		return "", "", false
	}
	if !isJWTShape(line) {
		return "", "", false
	}
	claims := jwtClaims(line)
	iss, _ := claims["iss"].(string)
	if iss != "https://auth.openai.com" && iss != "https://auth0.openai.com" {
		return "", "", false
	}
	prof, _ := claims["https://api.openai.com/profile"].(map[string]any)
	email, _ := prof["email"].(string)
	if email == "" {
		return "", "", false
	}
	if exp, _ := claims["exp"].(float64); exp > 0 && int64(exp) <= time.Now().Unix() {
		return "", "", false
	}
	return line, email, true
}

// ---- AccountSvc ----

type AccountSvc struct {
	fun.Ctx
	DB  *platform.DB
	Cfg *config.Config `fun:"auto"`
}

func (s *AccountSvc) viewOf(a store.ProviderAccount) dto.AccountView {
	v := dto.AccountView{
		Id: a.ID, Name: a.Name, Provider: a.Provider,
		Weight: a.Weight, Concurrency: a.Concurrency,
		RunningCount: a.RunningCount, SuccessCount: a.SuccessCount, FailedCount: a.FailedCount,
		Status: a.Status, Note: a.Note, Active: a.Active == 1,
		CreatedAt: parseDBTime(a.CreatedAt),
	}
	if a.PointsRemaining != nil {
		n := int64(*a.PointsRemaining)
		v.PointsRemaining = &n
	}
	if a.QuotaRemaining != nil {
		v.QuotaRemaining = a.QuotaRemaining
	}
	if a.QuotaResetAt != nil {
		v.QuotaResetAt = a.QuotaResetAt
	}
	if a.LastUsedAt != nil {
		v.LastUsedAt = parseDBTime(*a.LastUsedAt)
	}
	return v
}

// AdminList 服务端过滤分页：provider/status/search + 最新在前。
func (s *AccountSvc) AdminList(d dto.AccountListDto) (dto.AccountListView, error) {
	rows, err := s.DB.Q.ListProviderAccounts(context.Background())
	if err != nil {
		return dto.AccountListView{}, err
	}
	var filtered []store.ProviderAccount
	for _, a := range rows {
		if d.Provider != nil && *d.Provider != "" && a.Provider != *d.Provider {
			continue
		}
		if d.Status != nil && *d.Status != "" && a.Status != *d.Status {
			continue
		}
		if d.Search != nil && *d.Search != "" &&
			!strings.Contains(strings.ToLower(a.Name), strings.ToLower(*d.Search)) {
			continue
		}
		filtered = append(filtered, a)
	}
	total := int64(len(filtered))
	page, size := int64(1), int64(20)
	if d.Page != nil && *d.Page > 0 {
		page = *d.Page
	}
	if d.PageSize != nil && *d.PageSize > 0 && *d.PageSize <= 100 {
		size = *d.PageSize
	}
	start := (page - 1) * size
	if start >= total {
		return dto.AccountListView{Total: total, Accounts: []dto.AccountView{}}, nil
	}
	end := min(start+size, total)
	out := make([]dto.AccountView, 0, end-start)
	for _, a := range filtered[start:end] {
		out = append(out, s.viewOf(a))
	}
	return dto.AccountListView{Total: total, Accounts: out}, nil
}

// Add 批量导入：识别+去重 → inserting 状态落库 → 本地校验落 normal/failed。
func (s *AccountSvc) Add(d dto.AccountAddDto) (dto.AccountAddView, error) {
	ctx := context.Background()
	if d.Provider == "" || strings.TrimSpace(d.Credentials) == "" {
		return dto.AccountAddView{}, fun.Error(4001, "凭据不能为空")
	}
	weight, conc := d.Weight, d.Concurrency
	if weight < 1 || weight > 100 {
		weight = 1
	}
	if conc < 1 || conc > 100 {
		conc = 1
	}
	lines := strings.Split(strings.ReplaceAll(d.Credentials, "\r\n", "\n"), "\n")
	var imported, skipped int64
	var created []dto.AccountView
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		cred, name, ok := recognize(d.Provider, line)
		if !ok {
			skipped++
			continue
		}
		sum := sha256.Sum256([]byte(cred))
		cipher, err := EncryptKey(s.Cfg.DataSecret, cred)
		if err != nil {
			return dto.AccountAddView{}, err
		}
		if name == "" {
			name = fmt.Sprintf("%s", d.Provider)
		}
		if d.Name != nil && *d.Name != "" && len(lines) == 1 {
			name = *d.Name
		}
		before, _ := s.DB.Q.CountProviderAccounts(ctx)
		if err := s.DB.Q.InsertProviderAccount(ctx, store.InsertProviderAccountParams{
			Provider: d.Provider, Name: name, Credential: cipher,
			CredentialHash: hex.EncodeToString(sum[:]),
			Weight:         weight, Concurrency: conc, Status: "importing",
		}); err != nil {
			skipped++
			continue
		}
		after, _ := s.DB.Q.CountProviderAccounts(ctx)
		if after == before {
			skipped++ // 重复凭据
			continue
		}
		imported++
		// 找到刚插入的行回显
		all, _ := s.DB.Q.ListProviderAccounts(ctx)
		var newest *store.ProviderAccount
		for i := range all {
			if all[i].CredentialHash == hex.EncodeToString(sum[:]) {
				newest = &all[i]
				break
			}
		}
		if newest != nil {
			created = append(created, s.viewOf(*newest))
			go probeAccount(s.DB.Q, s.Cfg.DataSecret, newest.ID, cred, "", d.Provider)
		}
	}
	if created == nil {
		created = []dto.AccountView{} // nil slice 序列化成 null,前端 created.length 会崩
	}
	return dto.AccountAddView{Imported: imported, Skipped: skipped, Accounts: created}, nil
}

func (s *AccountSvc) Update(d dto.AccountUpdateDto) error {
	if d.Name == nil || strings.TrimSpace(*d.Name) == "" {
		return fun.Error(4001, "账号名不能为空")
	}
	weight, conc := int64(1), int64(1)
	if d.Weight != nil {
		weight = *d.Weight
	}
	if d.Concurrency != nil {
		conc = *d.Concurrency
	}
	return s.DB.Q.UpdateProviderAccount(context.Background(), store.UpdateProviderAccountParams{
		Name: *d.Name, Weight: weight, Concurrency: conc, ID: d.Id,
	})
}

func (s *AccountSvc) Toggle(d dto.AccountToggleDto) error {
	active := int64(0)
	if d.Active {
		active = 1
	}
	return s.DB.Q.SetAccountActive(context.Background(), store.SetAccountActiveParams{
		Active: active, ID: d.Id,
	})
}

func (s *AccountSvc) Delete(d dto.AccountDeleteDto) error {
	AIStudio(s.DB.Q, s.Cfg.DataSecret).EvictAccount(d.Id)
	return s.DB.Q.DeleteProviderAccount(context.Background(), d.Id)
}

func (s *AccountSvc) DeleteBatch(d dto.AccountDeleteBatchDto) (dto.AccountDeleteBatchView, error) {
	for _, id := range d.Ids {
		AIStudio(s.DB.Q, s.Cfg.DataSecret).EvictAccount(id)
		Adobe().EvictAccount(id)
		_ = s.DB.Q.DeleteProviderAccount(context.Background(), id)
	}
	return dto.AccountDeleteBatchView{Message: fmt.Sprintf("已删除 %d 个账号", len(d.Ids))}, nil
}

// probeAccount 导入后真实探测：chatgpt /conversation/init 读 image_gen 配额；
// aistudio 走免 WAA 的 ListModels+权益层探测。AuthFailed → failed（号死）；
// 网络错误 → failed 附注（可改回 retry 等下轮）。
func probeAccount(q *store.Queries, secret string, id int64, cred, proxy, provider string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if provider == "adobe" {
		// susi 凭据要走登录+MFA,放宽探测窗口
		if strings.HasPrefix(strings.TrimSpace(cred), "susi|") {
			var cancel2 context.CancelFunc
			ctx, cancel2 = context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel2()
		}
		status, note, name, quota, newCred := ProbeAdobe(ctx, cred, proxy)
		if name != "" {
			_, _ = q.SetAccountName(ctx, store.SetAccountNameParams{Name: name, ID: id})
		}
		if newCred != "" {
			if enc, err := EncryptKey(secret, newCred); err == nil {
				_, _ = q.SetAccountCredential(ctx, store.SetAccountCredentialParams{Credential: enc, ID: id, Provider: "adobe"})
			}
		}
		resetAt := NextAdobeReset().Unix()
		_ = q.SetAccountQuota(ctx, store.SetAccountQuotaParams{
			ID: id, Status: status, Note: note,
			QuotaRemaining: &quota, QuotaResetAt: &resetAt,
		})
		return
	}
	if provider == "aistudio" {
		status, note, email, newCred := ProbeAIStudio(ctx, []byte(cred), proxy)
		if email != "" {
			_, _ = q.SetAccountName(ctx, store.SetAccountNameParams{Name: email, ID: id})
		}
		if newCred != nil {
			if enc, err := EncryptKey(secret, string(newCred)); err == nil {
				_, _ = q.SetAccountCredential(ctx, store.SetAccountCredentialParams{Credential: enc, ID: id, Provider: "aistudio"})
			}
		}
		_ = q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: status, Note: note, ID: id})
		return
	}
	p := &chatgpt.Client{}
	quota, err := p.FetchQuota(ctx, cred, proxy)
	if err != nil {
		_ = q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "failed", Note: "探测失败: " + err.Error(), ID: id})
		return
	}
	if quota.AuthFailed {
		_ = q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: "failed", Note: "凭据失效（401）", ID: id})
		return
	}
	params := store.SetAccountQuotaParams{ID: id}
	switch {
	case quota.Remaining != nil && *quota.Remaining > 0:
		params.Status = "normal"
		r := int64(*quota.Remaining)
		params.QuotaRemaining = &r
	case quota.Remaining != nil:
		params.Status = "limited"
		params.QuotaRemaining = ptr[int64](0)
	default:
		params.Status = "normal" // 上游没给配额字段：能用但未知
	}
	if quota.ResetAfter != nil {
		t := quota.ResetAfter.Unix()
		params.QuotaResetAt = &t
	}
	_ = q.SetAccountQuota(ctx, params)
}

func ptr[T any](v T) *T { return &v }

// DecryptAccount 解密账号凭据明文（仅调度/转发内部使用）。
func DecryptAccount(secret string, a store.ProviderAccount) (string, error) {
	return DecryptKey(secret, a.Credential)
}
