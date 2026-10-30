package service

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// OutlookSvc 注册机邮箱池（Outlook/Microsoft Graph 凭据），绑定 AuthGuard。
type OutlookSvc struct {
	fun.Ctx
	DB  *platform.DB
	Cfg *config.Config `fun:"auto"`
}

func normalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// baseEmail 剥掉 local+tag 的 +tag 部分：裂变别名 local+N@d 与邮箱本体
// local@d 视为同一邮箱（号池匹配、去重都按本体算）。
func baseEmail(s string) string {
	s = normalizeEmail(s)
	at := strings.LastIndexByte(s, '@')
	if at <= 0 {
		return s
	}
	local := s[:at]
	if i := strings.IndexByte(local, '+'); i >= 0 {
		local = local[:i]
	}
	return local + s[at:]
}

// fissionEmail 生成本次注册的裂变别名：已产出 n 次的邮箱用 local+n@domain。
// local 里已有的 +tag 先剥掉再编号（导入的 foo+100@x 裂变走 foo+N@x）。
func fissionEmail(email string, n int64) string {
	at := strings.LastIndexByte(email, '@')
	if at <= 0 {
		return email
	}
	local := email[:at]
	if i := strings.IndexByte(local, '+'); i >= 0 {
		local = local[:i]
	}
	return local + "+" + strconv.FormatInt(n, 10) + email[at:]
}

// truncate 按字节截断（用于错误串展示，避免一长串上游报文落库）。
func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Import 批量导入 4 段凭据：email----password----client_id----refresh_token。
// 密码与 refresh_token 加密落库；重复邮箱跳过。
func (s *OutlookSvc) Import(d dto.OutlookImportDto) (dto.OutlookImportView, error) {
	ctx := context.Background()
	var out dto.OutlookImportView
	for _, line := range strings.Split(strings.ReplaceAll(d.Raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "----")
		email := normalizeEmail(parts[0])
		if !strings.Contains(email, "@") {
			out.Skipped++
			continue
		}
		var password, clientID, refreshToken, kind string
		switch {
		case len(parts) >= 4:
			kind = "outlook"
			password = strings.TrimSpace(parts[1])
			clientID = strings.TrimSpace(parts[2])
			refreshToken = strings.TrimSpace(parts[3])
			if clientID == "" || refreshToken == "" {
				out.Skipped++
				continue
			}
		case len(parts) >= 2 && strings.TrimSpace(parts[1]) != "":
			// mailapi 收码邮箱：email----取码地址（或裸 key）。
			kind = "mailapi"
			refreshToken = mailapiEndpoint(strings.TrimSpace(parts[1]))
		default:
			out.Skipped++
			continue
		}
		encPass, err := EncryptKey(s.Cfg.DataSecret, password)
		if err != nil {
			out.Skipped++
			continue
		}
		encRT, err := EncryptKey(s.Cfg.DataSecret, refreshToken)
		if err != nil {
			out.Skipped++
			continue
		}
		n, err := s.DB.Q.InsertOutlook(ctx, store.InsertOutlookParams{
			Email: email, Password: encPass, ClientID: clientID,
			RefreshToken: encRT, Status: "verifying", Kind: kind,
		})
		if err != nil || n == 0 {
			out.Skipped++
			continue
		}
		out.Imported++
	}
	return out, nil
}

// mailapiEndpoint 导入归一：整段 URL 原样存，裸 key 补全为取码地址。
func mailapiEndpoint(s string) string {
	if strings.Contains(s, "://") {
		return s
	}
	return "https://www.mailapi.pro/api/key=" + s
}

func (s *OutlookSvc) viewOf(ctx context.Context, o store.Outlook, hasAccount map[string]bool) dto.OutlookView {
	rtLen := int64(0)
	if plain, err := DecryptKey(s.Cfg.DataSecret, o.RefreshToken); err == nil {
		rtLen = int64(len(plain))
	}
	return dto.OutlookView{
		Id: o.ID, Email: o.Email, Status: o.Status, Note: o.Note,
		LastError: o.LastError, RtLen: rtLen, HasAccount: hasAccount[baseEmail(o.Email)],
		Kind: o.Kind, RegCount: o.RegCount,
		CreatedAt: parseDBTime(o.CreatedAt), UpdatedAt: parseDBTime(o.UpdatedAt),
	}
}

// List 邮箱池分页列表（服务端过滤）。
func (s *OutlookSvc) List(d dto.OutlookListDto) (dto.OutlookListView, error) {
	ctx := context.Background()
	rows, err := s.DB.Q.ListOutlooks(ctx)
	if err != nil {
		return dto.OutlookListView{}, err
	}
	accounts, _ := s.DB.Q.ListProviderAccounts(ctx)
	hasAccount := make(map[string]bool, len(accounts))
	for _, a := range accounts {
		if a.Provider == "openai" {
			hasAccount[baseEmail(a.Name)] = true
		}
	}

	var counts dto.OutlookCounts
	filtered := make([]store.Outlook, 0, len(rows))
	for _, o := range rows {
		counts.Total++
		switch o.Status {
		case "active":
			counts.Active++
			counts.Claimable++
		case "verifying":
			counts.Verifying++
		case "registering":
			counts.Registering++
		case "used":
			counts.Used++
			if o.RegCount < 2 {
				counts.Claimable++ // 裂变上限 2 次：未产满的 used 仍可领取
			}
		case "disabled":
			counts.Disabled++
		}
		if d.Email != nil && *d.Email != "" &&
			!strings.Contains(strings.ToLower(o.Email), strings.ToLower(strings.TrimSpace(*d.Email))) {
			continue
		}
		// 状态过滤：active 页签按"可领取"口径（含未产满的可裂变 used）。
		if d.Status != nil && *d.Status == "active" {
			if o.Status != "active" && !(o.Status == "used" && o.RegCount < 2) {
				continue
			}
		} else if d.Status != nil && *d.Status != "" && *d.Status != "all" && o.Status != *d.Status {
			continue
		}
		filtered = append(filtered, o)
	}

	total := int64(len(filtered))
	page, size := int64(1), int64(50)
	if d.Page != nil && *d.Page > 0 {
		page = *d.Page
	}
	if d.Size != nil && *d.Size > 0 && *d.Size <= 200 {
		size = *d.Size
	}
	start := (page - 1) * size
	if start >= total {
		return dto.OutlookListView{Items: []dto.OutlookView{}, Total: total, Counts: counts}, nil
	}
	end := min(start+size, total)
	items := make([]dto.OutlookView, 0, end-start)
	for _, o := range filtered[start:end] {
		items = append(items, s.viewOf(ctx, o, hasAccount))
	}
	return dto.OutlookListView{Items: items, Total: total, Counts: counts}, nil
}

// Delete 删除一条邮箱凭据。
func (s *OutlookSvc) Delete(d dto.OutlookIdDto) error {
	return s.DB.Q.DeleteOutlook(context.Background(), d.Id)
}

// DeleteMany 批量删除。
func (s *OutlookSvc) DeleteMany(d dto.OutlookIdsDto) error {
	ctx := context.Background()
	for _, id := range d.Ids {
		if err := s.DB.Q.DeleteOutlook(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// fetcher 按邮箱类型构造取件客户端：outlook 走 Graph，mailapi 走取码地址。
func (s *OutlookSvc) fetcher(o store.Outlook) (mailboxFetcher, error) {
	rt, err := DecryptKey(s.Cfg.DataSecret, o.RefreshToken)
	if err != nil {
		return nil, err
	}
	if o.Kind == "mailapi" {
		return NewMailapiFetcher(rt, "", nil), nil
	}
	return NewOutlookFetcher(o.Email, o.ClientID, rt, "", nil), nil
}

// Reset 手动把邮箱恢复为可注册（used/disabled/registering → active）。
func (s *OutlookSvc) Reset(d dto.OutlookIdsDto) error {
	ctx := context.Background()
	for _, id := range d.Ids {
		if err := s.DB.Q.SetOutlookStatus(ctx, store.SetOutlookStatusParams{
			Status: "active", LastError: "", ID: id,
		}); err != nil {
			return err
		}
	}
	return nil
}

// Verify 验证一条凭据（Graph 换 token），失效标记 disabled。
func (s *OutlookSvc) Verify(d dto.OutlookIdDto) (dto.OutlookView, error) {
	ctx := context.Background()
	o, err := s.DB.Q.GetOutlook(ctx, d.Id)
	if err != nil {
		return dto.OutlookView{}, fun.Error(4004, "邮箱不存在")
	}
	f, err := s.fetcher(o)
	if err != nil {
		return dto.OutlookView{}, fun.Error(4005, "凭据解密失败："+err.Error())
	}
	if verr := f.Verify(ctx); verr != nil {
		_ = s.DB.Q.SetOutlookStatus(ctx, store.SetOutlookStatusParams{
			Status: "disabled", LastError: truncate(verr.Error(), 200), ID: o.ID,
		})
		return dto.OutlookView{}, fun.Error(4005, "凭据失效："+verr.Error())
	}
	_ = s.DB.Q.SetOutlookStatus(ctx, store.SetOutlookStatusParams{
		Status: "active", LastError: "", ID: o.ID,
	})
	o.Status, o.LastError = "active", ""
	return s.viewOf(ctx, o, nil), nil
}

// VerifyMany 批量验证（10 并发）；Ids 为空 = 验证全部 verifying 状态的邮箱。
func (s *OutlookSvc) VerifyMany(d dto.OutlookIdsDto) (dto.OutlookVerifyManyView, error) {
	ctx := context.Background()
	rows, err := s.DB.Q.ListOutlooks(ctx)
	if err != nil {
		return dto.OutlookVerifyManyView{}, err
	}
	idSet := make(map[int64]bool, len(d.Ids))
	for _, id := range d.Ids {
		idSet[id] = true
	}
	targets := make([]store.Outlook, 0, len(rows))
	for _, o := range rows {
		if len(d.Ids) == 0 {
			if o.Status == "verifying" {
				targets = append(targets, o)
			}
			continue
		}
		if idSet[o.ID] {
			targets = append(targets, o)
		}
	}

	var mu sync.Mutex
	var ok, fail int64
	sem := make(chan struct{}, 10)
	var wg sync.WaitGroup
	for _, o := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func(o store.Outlook) {
			defer wg.Done()
			defer func() { <-sem }()
			f, ferr := s.fetcher(o)
			if ferr == nil {
				ferr = f.Verify(ctx)
			}
			mu.Lock()
			defer mu.Unlock()
			if ferr != nil {
				_ = s.DB.Q.SetOutlookStatus(ctx, store.SetOutlookStatusParams{
					Status: "disabled", LastError: truncate(ferr.Error(), 200), ID: o.ID,
				})
				fail++
				return
			}
			_ = s.DB.Q.SetOutlookStatus(ctx, store.SetOutlookStatusParams{
				Status: "active", LastError: "", ID: o.ID,
			})
			ok++
		}(o)
	}
	wg.Wait()
	return dto.OutlookVerifyManyView{Ok: ok, Fail: fail}, nil
}

// Mails 取件：最近邮件（Inbox+Junk，时间倒序）。
func (s *OutlookSvc) Mails(d dto.OutlookMailsDto) (dto.OutlookMailsView, error) {
	ctx := context.Background()
	o, err := s.DB.Q.GetOutlook(ctx, d.Id)
	if err != nil {
		return dto.OutlookMailsView{}, fun.Error(4004, "邮箱不存在")
	}
	f, err := s.fetcher(o)
	if err != nil {
		return dto.OutlookMailsView{}, fun.Error(4005, "凭据解密失败："+err.Error())
	}
	sums, err := f.Summaries(ctx)
	if err != nil {
		return dto.OutlookMailsView{}, fun.Error(4005, "取件失败："+err.Error())
	}
	items := make([]dto.OutlookMailView, 0, len(sums))
	for _, m := range sums {
		items = append(items, dto.OutlookMailView{
			Id: m.ID, From: m.From, FromName: m.FromName,
			Subject: m.Subject, ReceivedAt: m.ReceivedAt,
		})
	}
	return dto.OutlookMailsView{Items: items}, nil
}

// Body 拉某封邮件正文（HTML）。
func (s *OutlookSvc) Body(d dto.OutlookBodyDto) (dto.OutlookBodyView, error) {
	ctx := context.Background()
	o, err := s.DB.Q.GetOutlook(ctx, d.Id)
	if err != nil {
		return dto.OutlookBodyView{}, fun.Error(4004, "邮箱不存在")
	}
	f, err := s.fetcher(o)
	if err != nil {
		return dto.OutlookBodyView{}, fun.Error(4005, "凭据解密失败："+err.Error())
	}
	html, err := f.GetBody(ctx, d.MsgId)
	if err != nil {
		return dto.OutlookBodyView{}, fun.Error(4005, "正文加载失败："+err.Error())
	}
	return dto.OutlookBodyView{Content: html}, nil
}
