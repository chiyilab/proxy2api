// license.go 卡密授权:后台每 5s 向 cyi-box 校验中心复查一次,
// 未激活/失效时整站管理接口与 /v1 生成面一律拒用,前端弹出激活界面。
// 卡密首次校验即激活并绑定域名开始计时,之后仅同域名通过。
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

const (
	licenseAppID     = "app-5775343c"
	licenseVerifyURL = "https://box.cyi.cc/api/v1/license"
	licenseInterval  = 5 * time.Second
	licenseErrCode   = 4997
	licenseCardKey   = "license_card"
	licenseDomainKey = "license_domain"
)

// licenseStatus 校验循环维护的最近一次授权状态。
type licenseStatus struct {
	Valid     bool
	Msg       string
	Domain    string
	ExpiresAt int64
	CheckedAt int64
}

var licenseState struct {
	mu     sync.RWMutex
	status licenseStatus
}

func licenseGet() licenseStatus {
	licenseState.mu.RLock()
	defer licenseState.mu.RUnlock()
	return licenseState.status
}

func licenseSet(s licenseStatus) {
	s.CheckedAt = time.Now().Unix()
	licenseState.mu.Lock()
	licenseState.status = s
	licenseState.mu.Unlock()
}

// Licensed 授权闸门:guard 与 /v1 共用。
func Licensed() bool { return licenseGet().Valid }

// licenseHTTP 校验请求专用客户端:超时要短于复查间隔的数倍,
// 授权中心抖动时不许把循环拖死。
var licenseHTTP = &http.Client{Timeout: 8 * time.Second}

// licenseVerify 调授权中心;返回 code=1 时附带 expires_at。
func licenseVerify(card, domain string) (valid bool, msg string, expiresAt int64, err error) {
	url := fmt.Sprintf("%s?appid=%s&card=%s&domain=%s",
		licenseVerifyURL, licenseAppID,
		url.QueryEscape(strings.ToUpper(strings.TrimSpace(card))),
		url.QueryEscape(domain))
	resp, err := licenseHTTP.Get(url)
	if err != nil {
		return false, "", 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return false, "", 0, err
	}
	var out struct {
		Code      int    `json:"code"`
		Msg       string `json:"msg"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return false, "", 0, fmt.Errorf("授权中心响应解析失败")
	}
	return out.Code == 1, out.Msg, out.ExpiresAt, nil
}

// normalizeLicenseDomain 取纯主机名:去协议/路径/端口/末尾点,小写。
func normalizeLicenseDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.Index(d, "://"); i >= 0 {
		d = d[i+3:]
	}
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	if i := strings.Index(d, ":"); i >= 0 {
		d = d[:i]
	}
	return strings.TrimSuffix(d, ".")
}

// licenseCheckOnce 按 settings 里的卡密+域名校验一次并写回状态。
// 网络错误不翻转当前状态(授权中心抖动不踢人),只有明确的 code=0 才判失效。
func licenseCheckOnce(q *store.Queries) {
	ctx := context.Background()
	cardRow, _ := q.GetSetting(ctx, licenseCardKey)
	domainRow, _ := q.GetSetting(ctx, licenseDomainKey)
	card := strings.TrimSpace(cardRow.Value)
	domain := strings.TrimSpace(domainRow.Value)
	if card == "" {
		licenseSet(licenseStatus{Valid: false, Msg: "未激活"})
		return
	}
	valid, msg, expiresAt, err := licenseVerify(card, domain)
	if err != nil {
		// 授权中心不可达:保留上次结论,但从未成功过则视为未授权
		cur := licenseGet()
		if cur.CheckedAt == 0 && !cur.Valid {
			licenseSet(licenseStatus{Valid: false, Msg: "授权中心不可达: " + err.Error(), Domain: domain})
		}
		return
	}
	licenseSet(licenseStatus{Valid: valid, Msg: msg, Domain: domain, ExpiresAt: expiresAt})
}

// StartLicenseLoop 启动授权复查循环(5s 一次,立即先校验一次)。
func StartLicenseLoop(db *platform.DB) {
	go func() {
		licenseCheckOnce(db.Q)
		ticker := time.NewTicker(licenseInterval)
		defer ticker.Stop()
		for range ticker.C {
			licenseCheckOnce(db.Q)
		}
	}()
}

// maskCard 卡密脱敏展示:XXXX-****-****-XXXX。
func maskCard(card string) string {
	if len(card) <= 10 {
		return card
	}
	return card[:5] + strings.Repeat("*", len(card)-9) + card[len(card)-4:]
}

// ---- LicenseSvc ----

type LicenseSvc struct {
	fun.Ctx
	DB *platform.DB
}

// Status 授权状态(登录后可见):licensed/msg/domain/expires_at/卡密脱敏。
func (s *LicenseSvc) Status() (dto.LicenseStatusView, error) {
	st := licenseGet()
	cardRow, _ := s.DB.Q.GetSetting(context.Background(), licenseCardKey)
	return dto.LicenseStatusView{
		Licensed:  st.Valid,
		Msg:       st.Msg,
		Domain:    st.Domain,
		ExpiresAt: st.ExpiresAt,
		Card:      maskCard(strings.TrimSpace(cardRow.Value)),
		AppID:     licenseAppID,
		CheckedAt: st.CheckedAt,
	}, nil
}

// Activate 管理员输入卡密激活:先向授权中心校验,通过才写入 settings。
// domain 缺省取当前请求 Host;首激即绑定该域名开始计时。
func (s *LicenseSvc) Activate(d dto.LicenseActivateDto) (dto.LicenseStatusView, error) {
	card := strings.ToUpper(strings.TrimSpace(d.Card))
	if card == "" {
		return dto.LicenseStatusView{}, fun.Error(4001, "请输入卡密")
	}
	rawDomain := ""
	if d.Domain != nil {
		rawDomain = *d.Domain
	}
	domain := normalizeLicenseDomain(rawDomain)
	if domain == "" && s.RequestCtx != nil {
		domain = normalizeLicenseDomain(string(s.RequestCtx.Request.Host()))
	}
	if domain == "" {
		return dto.LicenseStatusView{}, fun.Error(4001, "缺少绑定域名")
	}
	valid, msg, expiresAt, err := licenseVerify(card, domain)
	if err != nil {
		return dto.LicenseStatusView{}, fun.Error(4002, "授权中心不可达: "+err.Error())
	}
	if !valid {
		return dto.LicenseStatusView{}, fun.Error(4002, msg)
	}
	ctx := context.Background()
	if err := s.DB.Q.UpsertSetting(ctx, store.UpsertSettingParams{Key: licenseCardKey, Value: card}); err != nil {
		return dto.LicenseStatusView{}, err
	}
	if err := s.DB.Q.UpsertSetting(ctx, store.UpsertSettingParams{Key: licenseDomainKey, Value: domain}); err != nil {
		return dto.LicenseStatusView{}, err
	}
	licenseSet(licenseStatus{Valid: true, Msg: msg, Domain: domain, ExpiresAt: expiresAt})
	return dto.LicenseStatusView{
		Licensed: true, Msg: msg, Domain: domain, ExpiresAt: expiresAt,
		Card: maskCard(card), AppID: licenseAppID, CheckedAt: time.Now().Unix(),
	}, nil
}
