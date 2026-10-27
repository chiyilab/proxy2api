package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/vivid2api/backend/internal/config"
	"github.com/cyi-cc/vivid2api/backend/internal/dto"
	"github.com/cyi-cc/vivid2api/backend/internal/platform"
	"github.com/cyi-cc/vivid2api/backend/internal/store"
)

var errNotFound = errors.New("记录不存在")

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
	quota, err := s.DB.Q.SumAccountQuota(ctx)
	if err != nil {
		return dto.DashboardStatsView{}, err
	}
	var active, enabled int64
	for _, a := range accounts {
		if a.Status == "normal" && a.Active == 1 {
			active++
		}
	}
	for _, m := range models {
		if m.Enabled == 1 {
			enabled++
		}
	}
	failedF, _ := stats.Failed.(float64)
	quotaF, _ := quota.(float64)
	var failBp int64
	if stats.Calls > 0 {
		failBp = int64(failedF) * 10000 / stats.Calls
	}
	return dto.DashboardStatsView{
		TodayCalls:     stats.Calls,
		TodayFailed:    int64(failedF),
		FailureRateBp:  failBp,
		ActiveAccounts: active,
		TotalAccounts:  int64(len(accounts)),
		QuotaRemaining: int64(quotaF),
		ModelCount:     int64(len(models)),
		EnabledModels:  enabled,
	}, nil
}

// ---- ChannelSvc ----

type ChannelSvc struct {
	fun.Ctx
	DB  *platform.DB
	Up  *UpstreamClient
	Cfg *config.Config `fun:"auto"`
}

func (s *ChannelSvc) decrypt(ch store.Channel) (string, error) {
	return DecryptKey(s.Cfg.DataSecret, ch.ApiKey)
}

// List 账号列表（对齐老账号池：search/enabled 过滤 + 分页，最新在前）。
// 行内含绑定模型、成功/失败调用、累计积分、最后调用、实时上游余额。
func (s *ChannelSvc) List(d dto.ChannelListDto) (dto.ChannelListView, error) {
	ctx := context.Background()
	rows, err := s.DB.Q.ListChannels(ctx)
	if err != nil {
		return dto.ChannelListView{}, err
	}
	var filtered []store.Channel
	for _, c := range rows {
		if d.Enabled != nil && (c.Enabled == 1) != *d.Enabled {
			continue
		}
		if d.Search != nil && *d.Search != "" {
			kw := strings.ToLower(*d.Search)
			if !strings.Contains(strings.ToLower(c.Name), kw) && !strings.Contains(strings.ToLower(c.BaseUrl), kw) {
				continue
			}
		}
		filtered = append(filtered, c)
	}
	for i, j := 0, len(filtered)-1; i < j; i, j = i+1, j-1 {
		filtered[i], filtered[j] = filtered[j], filtered[i]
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
		return dto.ChannelListView{Total: total, Accounts: []dto.ChannelView{}}, nil
	}
	end := start + size
	if end > total {
		end = total
	}
	pageRows := filtered[start:end]

	views := make([]dto.ChannelView, 0, len(pageRows))
	for _, c := range pageRows {
		models, _ := s.DB.Q.ChannelModelNames(ctx, c.ID)
		success, _ := s.DB.Q.CountChannelSuccess(ctx, &c.ID)
		failed, _ := s.DB.Q.CountChannelFailed(ctx, &c.ID)
		used, _ := s.DB.Q.SumChannelCost(ctx, &c.ID)
		last, _ := s.DB.Q.LastChannelCallAt(ctx, &c.ID)
		if models == nil {
			models = []string{}
		}
		v := dto.ChannelView{
			Id:           c.ID,
			Name:         c.Name,
			BaseUrl:      c.BaseUrl,
			KeyMask:      keyMask(c.ApiKey),
			Enabled:      c.Enabled == 1,
			Priority:     c.Priority,
			Models:       models,
			SuccessCount: success,
			FailedCount:  failed,
			CreatedAt:    parseDBTime(c.CreatedAt),
		}
		if f, ok := used.(float64); ok {
			v.UsedCredits = int64(f)
		}
		if t, ok := last.(string); ok && t != "" {
			v.LastUsedAt = parseDBTime(t)
		}
		views = append(views, v)
	}
	// 并发拉上游余额：解密失败/上游未实现/超时 → nil（前端显 "-"）
	var wg sync.WaitGroup
	for i := range views {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			apiKey, err := DecryptKey(s.Cfg.DataSecret, pageRows[i].ApiKey)
			if err != nil {
				return
			}
			bctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if bal, err := s.Up.Balance(bctx, pageRows[i].BaseUrl, apiKey); err == nil && bal != nil {
				views[i].UpstreamBalance = bal
			}
		}()
	}
	wg.Wait()
	return dto.ChannelListView{Total: total, Accounts: views}, nil
}

// keyMask 不明文回显：vk_ 前缀 + 掩码。
func keyMask(_ string) string { return "vk_…••••••" }

// Save 新增/编辑账号；ApiKey 留空=编辑保持原值，否则 AES-GCM 密文落库。
func (s *ChannelSvc) Save(d dto.SaveChannelDto) (dto.ChannelView, error) {
	ctx := context.Background()
	if strings.TrimSpace(d.Name) == "" {
		return dto.ChannelView{}, fun.Error(4001, "请填写账号名称")
	}
	base, err := NormalizeBaseURL(d.BaseUrl)
	if err != nil {
		return dto.ChannelView{}, fun.Error(4001, err.Error())
	}
	priority := d.Priority
	if priority < 1 || priority > 100 {
		return dto.ChannelView{}, fun.Error(4001, "优先级需为 1-100 的整数")
	}

	if d.Id == 0 {
		if strings.TrimSpace(d.ApiKey) == "" {
			return dto.ChannelView{}, fun.Error(4001, "请填写 API Key")
		}
		cipher, err := EncryptKey(s.Cfg.DataSecret, d.ApiKey)
		if err != nil {
			return dto.ChannelView{}, err
		}
		ch, err := s.DB.Q.CreateChannel(ctx, store.CreateChannelParams{
			Name: d.Name, Type: "vivid", BaseUrl: base, ApiKey: cipher,
			Priority: priority,
		})
		if err != nil {
			return dto.ChannelView{}, err
		}
		if !d.Enabled {
			_ = s.DB.Q.SetChannelEnabled(ctx, store.SetChannelEnabledParams{Enabled: 0, ID: ch.ID})
		}
		return s.viewOf(ctx, ch.ID)
	}

	ch, err := s.DB.Q.GetChannelByID(ctx, d.Id)
	if err != nil {
		return dto.ChannelView{}, errNotFound
	}
	apiKey := ch.ApiKey
	if strings.TrimSpace(d.ApiKey) != "" {
		cipher, err := EncryptKey(s.Cfg.DataSecret, d.ApiKey)
		if err != nil {
			return dto.ChannelView{}, err
		}
		apiKey = cipher
	}
	if err := s.DB.Q.UpdateChannel(ctx, store.UpdateChannelParams{
		Name: d.Name, Type: "vivid", BaseUrl: base, ApiKey: apiKey,
		Priority: priority, ID: d.Id,
	}); err != nil {
		return dto.ChannelView{}, err
	}
	_ = s.DB.Q.SetChannelEnabled(ctx, store.SetChannelEnabledParams{Enabled: bool2int(d.Enabled), ID: d.Id})
	return s.viewOf(ctx, d.Id)
}

func (s *ChannelSvc) viewOf(ctx context.Context, id int64) (dto.ChannelView, error) {
	ch, err := s.DB.Q.GetChannelByID(ctx, id)
	if err != nil {
		return dto.ChannelView{}, err
	}
	models, _ := s.DB.Q.ChannelModelNames(ctx, ch.ID)
	if models == nil {
		models = []string{}
	}
	return dto.ChannelView{
		Id: ch.ID, Name: ch.Name, BaseUrl: ch.BaseUrl, KeyMask: keyMask(ch.ApiKey),
		Enabled: ch.Enabled == 1, Priority: ch.Priority, Models: models,
		CreatedAt: parseDBTime(ch.CreatedAt),
	}, nil
}

// Delete 删账号 + 其绑定映射（号池删除即整体摘除）。
func (s *ChannelSvc) Delete(d dto.DeleteChannelDto) error {
	if err := s.DB.Q.DeleteChannelMappings(context.Background(), d.Id); err != nil {
		return err
	}
	return s.DB.Q.DeleteChannel(context.Background(), d.Id)
}

// FetchModels 拉上游 /v1/models：ID>0 用库内密钥，否则表单预览。
func (s *ChannelSvc) FetchModels(d dto.FetchChannelModelsDto) ([]dto.ChannelModelSpec, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var base, apiKey string
	var existing *store.Channel
	if d.Id != nil && *d.Id > 0 {
		ch, err := s.DB.Q.GetChannelByID(ctx, *d.Id)
		if err != nil {
			return nil, errNotFound
		}
		existing = &ch
		base, apiKey = ch.BaseUrl, ""
		key, err := s.decrypt(ch)
		if err != nil {
			return nil, fun.Error(5001, "密钥解密失败")
		}
		apiKey = key
	} else {
		if d.BaseUrl == nil {
			return nil, fun.Error(4001, "请填写上游地址")
		}
		var err error
		base, err = NormalizeBaseURL(*d.BaseUrl)
		if err != nil {
			return nil, fun.Error(4001, err.Error())
		}
		if d.ApiKey != nil {
			apiKey = *d.ApiKey
		}
	}
	list, err := s.Up.Models(ctx, base, apiKey)
	if err != nil {
		var ue *UpstreamError
		if errors.As(err, &ue) {
			return nil, fun.Error(4002, ue.Msg)
		}
		return nil, err
	}
	imported := map[string]bool{}
	if existing != nil {
		names, _ := s.DB.Q.ChannelModelNames(ctx, existing.ID)
		for _, n := range names {
			imported[n] = true
		}
	}
	out := make([]dto.ChannelModelSpec, 0, len(list))
	for _, m := range list {
		spec := dto.ChannelModelSpec{
			Id: m.ID, Kind: m.Kind, Qualities: m.Qualities,
			RefImages: m.RefImages, RefVideos: m.RefVideos,
			Imported: imported[m.ID],
		}
		if spec.Qualities == nil {
			spec.Qualities = []string{}
		}
		if m.Duration != nil {
			spec.Duration = &dto.V1ModelDur{
				Mode: m.Duration.Mode, Seconds: m.Duration.Seconds,
				Min: m.Duration.Min, Max: m.Duration.Max, Options: m.Duration.Options,
			}
		}
		out = append(out, spec)
	}
	return out, nil
}

// ImportModels 勾选导入：spec 快照 + 别名入库（幂等，重导刷新规格）。
func (s *ChannelSvc) ImportModels(d dto.ImportChannelModelsDto) error {
	ctx := context.Background()
	if _, err := s.DB.Q.GetChannelByID(ctx, d.Id); err != nil {
		return errNotFound
	}
	for _, m := range d.Models {
		// 时长模式只接受 options / range（fixed 已废弃，固定时长用 options+单值）。
		if m.Duration != nil {
			if err := normalizeDuration(m.Duration); err != nil {
				return fmt.Errorf("模型 %s: %w", m.Id, err)
			}
		}
		public := strings.TrimSpace(m.Alias)
		if public == "" {
			public = m.Id
		}
		specJSON, _ := json.Marshal(m)
		if _, err := s.DB.Q.UpsertModel(ctx, store.UpsertModelParams{
			PublicName: public, UpstreamModel: m.Id, Spec: string(specJSON),
		}); err != nil {
			return err
		}
	}
	return nil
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
		v.SuccessCount, _ = s.DB.Q.CountModelSuccess(ctx, m.PublicName)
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
func normalizeDuration(d *dto.V1ModelDur) error {
	switch strings.ToLower(strings.TrimSpace(d.Mode)) {
	case "options":
		if len(d.Options) == 0 {
			return fmt.Errorf("时长模式 options 需要至少一个时长值")
		}
		d.Mode = "options"
		return nil
	case "range":
		if d.Min <= 0 || d.Max <= 0 || d.Max < d.Min {
			return fmt.Errorf("时长模式 range 需要合法 min/max")
		}
		d.Mode = "range"
		return nil
	default:
		return fmt.Errorf("时长模式仅支持 options / range")
	}
}
