package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

func bool2int(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func cents(v float64) int64 { return int64(v * 100) }

// parseDBTime "2006-01-02 15:04:05"(UTC) → Unix 秒；异常返回 0。
func parseDBTime(s string) int64 {
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		return 0
	}
	return t.Unix()
}

// cstDBTime "2006-01-02 15:04:05"(UTC) → "01-02 15:04:05"(UTC+8,去年)。
// 解析失败原样返回,不吞原始串。
func cstDBTime(s string) string {
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		return s
	}
	return t.UTC().Add(8 * time.Hour).Format("01-02 15:04:05")
}

// ---- DashboardSvc ----

type DashboardSvc struct {
	fun.Ctx
	DB *platform.DB
}

// Stats 今日调用/成本、渠道活跃、失败率（基点）、令牌额度汇总。
func (s *DashboardSvc) Stats() (dto.DashboardStatsView, error) {
	ctx := context.Background()
	today := time.Now().UTC().Format("2006-01-02") + " 00:00:00"
	stats, err := s.DB.Q.RequestLogStats(ctx, today)
	if err != nil {
		return dto.DashboardStatsView{}, err
	}
	accounts, err := s.DB.Q.ListProviderAccounts(ctx)
	if err != nil {
		return dto.DashboardStatsView{}, err
	}
	models, err := s.DB.Q.ListModels(ctx)
	if err != nil {
		return dto.DashboardStatsView{}, err
	}
	var active, enabled, quotaSum, quotaKnown, quotaUnknown int64
	for _, a := range accounts {
		// 与调度口径一致：normal + 启用 + 额度未知或仍有余额才算可用。
		// quota_remaining=0 说明已耗尽（本地消耗后不会自动翻 limited）。
		if a.Status != "normal" || a.Active != 1 {
			continue
		}
		if a.QuotaRemaining != nil && *a.QuotaRemaining <= 0 {
			continue
		}
		active++
		if a.QuotaRemaining != nil {
			quotaSum += *a.QuotaRemaining
			quotaKnown++
		} else {
			quotaUnknown++
		}
	}
	for _, m := range models {
		if m.Enabled == 1 {
			enabled++
		}
	}
	failedF, _ := stats.Failed.(float64)
	var failBp int64
	if stats.Calls > 0 {
		failBp = int64(failedF) * 10000 / stats.Calls
	}
	v := dto.DashboardStatsView{
		TodayCalls:     stats.Calls,
		TodayFailed:    int64(failedF),
		FailureRateBp:  failBp,
		ActiveAccounts: active,
		TotalAccounts:  int64(len(accounts)),
		QuotaRemaining: quotaSum,
		QuotaKnown:     quotaKnown,
		QuotaUnknown:   quotaUnknown,
		ModelCount:     int64(len(models)),
		EnabledModels:  enabled,
		RunningTasks:   int64(RunningTotal()),
	}
	if PostprocSnapshot != nil {
		v.PostprocInflight, v.PostprocCap = PostprocSnapshot()
	}
	if SystemSnapshot != nil {
		v.CPUPercent, v.MemUsedBytes, v.MemMaxBytes = SystemSnapshot()
	}
	return v, nil
}

// ---- ModelSvc ----

type ModelSvc struct {
	fun.Ctx
	DB  *platform.DB
	Cfg *config.Config `fun:"auto"`
}

// List 模型行：spec 解码 + 本端成功调用数（号池内模型，不绑渠道）。
func (s *ModelSvc) List() ([]dto.ModelView, error) {
	ctx := context.Background()
	mappings, err := s.DB.Q.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]dto.ModelView, 0, len(mappings))
	for _, m := range mappings {
		v := dto.ModelView{
			Id: m.ID, PublicName: m.PublicName, UpstreamModel: m.UpstreamModel,
			Provider:  m.Provider,
			Enabled:   m.Enabled == 1,
			Qualities: []string{}, Prices: []dto.ModelPrice{}, DurationOptions: []int64{},
		}
		var spec dto.ChannelModelSpec
		if m.Spec != "" && json.Unmarshal([]byte(m.Spec), &spec) == nil {
			v.Kind = spec.Kind
			v.Qualities = spec.Qualities
			v.RefImageMax = spec.RefImages
			v.RefVideoMax = spec.RefVideos
			v.RefAudioMax = spec.RefAudios
			v.RefVideoSeconds = spec.RefVideoSeconds
			v.RefAudioSeconds = spec.RefAudioSeconds
			if spec.Duration != nil {
				v.DurationMode = spec.Duration.Mode
				v.DurationMin = spec.Duration.Min
				v.DurationMax = spec.Duration.Max
				v.DurationOptions = spec.Duration.Options
			}
		}
		if v.Qualities == nil {
			v.Qualities = []string{}
		}
		if m.Prices != "" {
			var p map[string]int64
			if json.Unmarshal([]byte(m.Prices), &p) == nil {
				for _, q := range v.Qualities {
					v.Prices = append(v.Prices, dto.ModelPrice{Quality: q, Price: p[q]})
				}
			}
		}
		v.SuccessCount = m.SuccessCount // 持久计数，不再依赖 request_logs（日志会定期清理）
		out = append(out, v)
	}
	return out, nil
}

// Save 模型上下架：转发不计费，enabled 是唯一状态。
func (s *ModelSvc) Save(d dto.SaveModelDto) error {
	return s.DB.Q.SetModelEnabled(context.Background(), store.SetModelEnabledParams{
		Enabled: bool2int(d.Enabled), ID: d.Id,
	})
}

func (s *ModelSvc) Delete(d dto.TokenDeleteDto) error {
	return s.DB.Q.DeleteModel(context.Background(), d.Id)
}

// ---- TokenSvc ----

type TokenSvc struct {
	fun.Ctx
	DB *platform.DB
}

func (s *TokenSvc) List() ([]dto.TokenView, error) {
	rows, err := s.DB.Q.ListTokens(context.Background())
	if err != nil {
		return nil, err
	}
	out := make([]dto.TokenView, 0, len(rows))
	for _, t := range rows {
		exp := ""
		if t.ExpireAt != nil {
			exp = *t.ExpireAt
		}
		out = append(out, dto.TokenView{
			ID: t.ID, Name: t.Name, KeyPrefix: t.KeyPrefix,
			QuotaTotalCents: cents(t.QuotaTotal), QuotaUsedCents: cents(t.QuotaUsed),
			ExpireAt: exp, Enabled: t.Enabled == 1, CreatedAt: parseDBTime(t.CreatedAt),
		})
	}
	return out, nil
}

// Create 生成 v2k_ 令牌：明文回一次，库内只存 sha256 + 前 10 位前缀。
func (s *TokenSvc) Create(d dto.TokenSaveDto) (dto.TokenCreatedView, error) {
	if strings.TrimSpace(d.Name) == "" {
		return dto.TokenCreatedView{}, fun.Error(4001, "请填写令牌名称")
	}
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	key := "v2k_" + hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(key))
	var exp *string
	if e := strings.TrimSpace(d.ExpireAt); e != "" {
		exp = &e
	}
	sess, _ := SessionFrom(s.RequestCtx)
	t, err := s.DB.Q.CreateToken(context.Background(), store.CreateTokenParams{
		UserID: sess.userID, Name: d.Name,
		KeyHash: hex.EncodeToString(sum[:]), KeyPrefix: key[:10],
		QuotaTotal: float64(d.QuotaTotalCents) / 100, ExpireAt: exp,
	})
	if err != nil {
		return dto.TokenCreatedView{}, err
	}
	return dto.TokenCreatedView{Id: t.ID, Key: key, Name: t.Name, KeyPrefix: t.KeyPrefix}, nil
}

func (s *TokenSvc) Toggle(d dto.TokenToggleDto) error {
	return s.DB.Q.SetTokenEnabled(context.Background(), store.SetTokenEnabledParams{
		Enabled: bool2int(d.Enabled), ID: d.Id,
	})
}

func (s *TokenSvc) Delete(d dto.TokenDeleteDto) error {
	return s.DB.Q.DeleteToken(context.Background(), d.Id)
}

// Default 接入密钥当前态（单令牌制：最新一枚就是对外密钥）。
func (s *TokenSvc) Default() (dto.TokenDefaultView, error) {
	t, err := s.DB.Q.GetLatestToken(context.Background())
	if err != nil {
		return dto.TokenDefaultView{Exists: false}, nil
	}
	return dto.TokenDefaultView{
		Exists: true, Id: t.ID, Name: t.Name, KeyPrefix: t.KeyPrefix,
		Enabled: t.Enabled == 1, CreatedAt: parseDBTime(t.CreatedAt),
	}, nil
}

// Regenerate 重建接入密钥：清掉全部旧令牌再发一枚，明文只回这一次。
func (s *TokenSvc) Regenerate() (dto.TokenCreatedView, error) {
	ctx := context.Background()
	if err := s.DB.Q.DeleteAllTokens(ctx); err != nil {
		return dto.TokenCreatedView{}, err
	}
	sess, _ := SessionFrom(s.RequestCtx)
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	key := "v2k_" + hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(key))
	t, err := s.DB.Q.CreateToken(ctx, store.CreateTokenParams{
		UserID: sess.userID, Name: "接入密钥",
		KeyHash: hex.EncodeToString(sum[:]), KeyPrefix: key[:10],
		QuotaTotal: 0,
	})
	if err != nil {
		return dto.TokenCreatedView{}, err
	}
	return dto.TokenCreatedView{Id: t.ID, Key: key, Name: t.Name, KeyPrefix: t.KeyPrefix}, nil
}

// ---- SystemSvc ----

type SystemSvc struct {
	fun.Ctx
	DB  *platform.DB
	Cfg *config.Config `fun:"auto"`
}

func (s *SystemSvc) Info() (dto.SystemInfoView, error) {
	ctx := context.Background()
	models, err := s.DB.Q.ListModels(ctx)
	if err != nil {
		return dto.SystemInfoView{}, err
	}
	accounts, err := s.DB.Q.ListProviderAccounts(ctx)
	if err != nil {
		return dto.SystemInfoView{}, err
	}
	return dto.SystemInfoView{
		Storage: "sqlite", Models: int64(len(models)), Accounts: int64(len(accounts)),
		Version: "v0.1.0", StartedAt: startedAt.Format("2006-01-02 15:04:05"),
	}, nil
}

var startedAt = time.Now()

// ---- LogSvc ----

type LogSvc struct {
	fun.Ctx
	DB *platform.DB
}

func (s *LogSvc) List(d dto.LogListDto) (dto.LogListView, error) {
	ctx := context.Background()
	page, size := d.Page, d.Size
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	total, err := s.DB.Q.CountRequestLogs(ctx)
	if err != nil {
		return dto.LogListView{}, err
	}
	rows, err := s.DB.Q.ListRequestLogs(ctx, store.ListRequestLogsParams{
		Limit: size, Offset: (page - 1) * size,
	})
	if err != nil {
		return dto.LogListView{}, err
	}
	tokens, _ := s.DB.Q.ListTokens(ctx)
	accounts, _ := s.DB.Q.ListProviderAccounts(ctx)
	tName := map[int64]string{}
	for _, t := range tokens {
		tName[t.ID] = t.Name
	}
	aName := map[int64]string{}
	for _, a := range accounts {
		aName[a.ID] = a.Name
	}
	items := make([]dto.LogView, 0, len(rows))
	for _, r := range rows {
		v := dto.LogView{
			ID: r.ID, CreatedAt: cstDBTime(r.CreatedAt), Model: r.Model, Prompt: r.Prompt,
			Params: r.Params, UpstreamURL: r.UpstreamUrl, DurationMs: r.DurationMs, Status: r.Status,
			Error: r.Error,
		}
		if r.TokenID != nil {
			v.TokenName = tName[*r.TokenID]
		}
		if r.AccountID != nil {
			v.AccountName = aName[*r.AccountID]
		}
		if r.ClientIp != nil {
			v.ClientIP = *r.ClientIp
		}
		items = append(items, v)
	}
	return dto.LogListView{Total: total, Items: items}, nil
}

// ---- UserSvc ----

type UserSvc struct {
	fun.Ctx
	DB *platform.DB
}

func (s *UserSvc) List() ([]dto.UserView, error) {
	rows, err := s.DB.Q.ListUsers(context.Background())
	if err != nil {
		return nil, err
	}
	out := make([]dto.UserView, 0, len(rows))
	for _, u := range rows {
		out = append(out, dto.UserView{
			Id: u.ID, Username: u.Username, Email: u.Email, Role: u.Role,
			Status: u.Status, CreatedAt: parseDBTime(u.CreatedAt),
		})
	}
	return out, nil
}

// normalizeDuration 校验/规整时长模式：只允许 options / range；
// 单值固定时长必须写成 options（[n]），fixed 已废弃。
