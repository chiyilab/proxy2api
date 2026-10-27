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
	"github.com/cyi-cc/vivid2api/backend/internal/browserx"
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
func recognize(provider, line string) (cred, name string, ok bool) {
	line = strings.TrimSpace(line)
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
	var lastImportErr error
	var created []dto.AccountView
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		var cred, name string
		var ok bool
		var pendingExp *int64
		// 新导入格式（浏览器登录型）：
		//   Google/Flow  : 账号----密码----2FA
		//   OpenAI       : 账号----密码----2FA----accesstoken
		// 浏览器不可用时拒绝导入，不静默降级。
		if d.Provider == "aistudio" {
			if email, pass, totp, isLogin := parseLoginFormat(line); isLogin {
				if ready, msg := browserx.Status(); !ready {
					return dto.AccountAddView{}, fun.Error(5031, "浏览器未就绪，拒绝导入："+msg)
				}
				cookie, lerr := browserx.LoginTOTP(ctx, email, pass, totp)
				if lerr != nil {
					skipped++
					lastImportErr = lerr
					continue
				}
				// 浏览器给的是 Cookie 头，AI Studio 探测/运行时要的是 storage state JSON，
				// 这里必须转换（否则探测报 invalid character 'S'）。
				state, serr := aistudio.StorageStateFromCookieHeader(cookie)
				if serr != nil {
					skipped++
					lastImportErr = fmt.Errorf("登录成功但 Cookie 转换失败: %w", serr)
					continue
				}
				cred, name, ok = string(state), email, true
			}
		} else if d.Provider == "openai" {
			if email, pass, totp, token, isLogin := parseOpenAIFormat(line); isLogin {
				if token == "" {
					if ready, msg := browserx.Status(); !ready {
						return dto.AccountAddView{}, fun.Error(5031, "浏览器未就绪，拒绝导入："+msg)
					}
				}
				accProxy, _ := ResolveUpstreamProxy(ctx, s.DB.Q)
				env, exp, lerr := buildOpenAICredential(ctx, accProxy, email, pass, totp, token)
				if lerr != nil {
					skipped++
					lastImportErr = lerr
					continue
				}
				cred, name, ok = env, email, true
				pendingExp = &exp
			}
		}
		if !ok {
			cred, name, ok = recognize(d.Provider, line)
		}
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
			// 登录型 OpenAI 凭据：落 token 到期时间，供提前 30 分钟刷新
			if pendingExp != nil {
				_ = s.DB.Q.SetAccountTokenExpiry(ctx, newest.ID, *pendingExp, cipher)
			}
			// 探测要拿纯 token（信封 JSON 会被上游判 401）
			probeCred := cred
			if d.Provider == "openai" {
				probeCred = OpenAIAccessToken(cred)
			}
			go probeAccount(s.DB.Q, s.Cfg.DataSecret, newest.ID, probeCred, "", d.Provider)
		}
	}
	if created == nil {
		created = []dto.AccountView{} // nil slice 序列化成 null,前端 created.length 会崩
	}
	if imported == 0 && lastImportErr != nil {
		return dto.AccountAddView{}, fun.Error(5032, "导入失败："+lastImportErr.Error())
	}
	return dto.AccountAddView{Imported: imported, Skipped: skipped, Accounts: created}, nil
}

// parseLoginFormat 解析「账号----密码----2FA密钥」；2FA 允许为空（无 2FA 的号）。
func parseLoginFormat(line string) (email, pass, totp string, ok bool) {
	parts := strings.Split(line, "----")
	if len(parts) < 2 {
		return "", "", "", false
	}
	email = strings.TrimSpace(parts[0])
	pass = strings.TrimSpace(parts[1])
	if len(parts) >= 3 {
		totp = strings.TrimSpace(parts[2])
	}
	if !strings.Contains(email, "@") || pass == "" {
		return "", "", "", false
	}
	return email, pass, totp, true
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
		// 额度列展示 Flow 积分（Google 账号池与 AI Studio 共用；引擎可读时顺手刷新）
		if email != "" && status == "normal" {
			credits, flowCred, cerr := FlowRegister(ctx, q, cred, email, proxy)
			if flowCred != nil {
				if enc, err := EncryptKey(secret, string(flowCred)); err == nil {
					_, _ = q.SetAccountCredential(ctx, store.SetAccountCredentialParams{Credential: enc, ID: id, Provider: "aistudio"})
				}
			}
			if cerr == nil {
				c := int64(credits)
				_, _ = q.SyncAccountQuota(ctx, store.SyncAccountQuotaParams{ID: id, QuotaRemaining: &c, Provider: "aistudio"})
			} else {
				// Flow 绑定失败不影响 AI Studio 可用性，但要把原因写进备注，
				// 否则额度列只会显示“—”，看不出是引擎没连通还是 cookie 缺 OSID。
				note = note + " · Flow 未绑定: " + truncateStr(cerr.Error(), 120)
				_ = q.SetAccountStatus(ctx, store.SetAccountStatusParams{Status: status, Note: note, ID: id})
			}
		}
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
// OpenAI 登录型凭据是 JSON 信封，这里统一还原成 accessToken，
// 否则探测/配额/测试/生成都会把整段 JSON 当 token 发给上游（401）。
func DecryptAccount(secret string, a store.ProviderAccount) (string, error) {
	plain, err := DecryptKey(secret, a.Credential)
	if err != nil {
		return "", err
	}
	if a.Provider == "openai" {
		return OpenAIAccessToken(plain), nil
	}
	return plain, nil
}
