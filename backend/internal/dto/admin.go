package dto

// 管理端 DTO：字段名对齐前端（vivid 渠道/模型页契约）。
// fun 不支持 float64——金额/配额一律"分"(int64)，比率"基点"(1/100%)。

// ---- 账号（渠道）----

// ChannelView 账号行：本端统计 + 实时上游余额（拉不到为 null，前端显 "-"）。
type ChannelView struct {
	Id              int64    `json:"id"`
	Name            string   `json:"name"`
	BaseUrl         string   `json:"baseUrl"`
	KeyMask         string   `json:"keyMask"`
	Enabled         bool     `json:"enabled"`
	Priority        int64    `json:"priority"`
	Models          []string `json:"models"`
	SuccessCount    int64    `json:"successCount"`
	FailedCount     int64    `json:"failedCount"`
	UsedCredits     int64    `json:"usedCredits"`
	UpstreamBalance *int64   `json:"upstreamBalance"`
	CreatedAt       int64    `json:"createdAt"`  // Unix 秒
	LastUsedAt      int64    `json:"lastUsedAt"` // Unix 秒，0=未调用
}

// ChannelListDto 账号列表过滤（对齐老账号池：search/status/分页）。
// fun 约束：可省略字段一律指针。
type ChannelListDto struct {
	Search   *string `json:"search"`
	Enabled  *bool   `json:"enabled"`
	Page     *int64  `json:"page"`
	PageSize *int64  `json:"pageSize"`
}

// ChannelListView 分页回包。
type ChannelListView struct {
	Total    int64         `json:"total"`
	Accounts []ChannelView `json:"accounts"`
}

// SaveChannelDto 新增/编辑账号；ID=0 新增。ApiKey 留空 = 编辑时保持原值。
type SaveChannelDto struct {
	Id       int64  `json:"id"`
	Name     string `json:"name"`
	BaseUrl  string `json:"baseUrl"`
	ApiKey   string `json:"apiKey"`
	Priority int64  `json:"priority"`
	Enabled  bool   `json:"enabled"`
}

type DeleteChannelDto struct {
	Id int64 `json:"id"`
}

// FetchChannelModelsDto 拉上游模型：Id>0 读库内渠道密钥，
// 否则用表单 BaseUrl+ApiKey 预览（新增保存前）。
// fun 约束：可能被前端省略的字段必须是指针。
type FetchChannelModelsDto struct {
	Id      *int64  `json:"id"`
	BaseUrl *string `json:"baseUrl"`
	ApiKey  *string `json:"apiKey"`
}

// ChannelModelSpec 上游模型规格（/v1/models 透传 + 别名/已导入标记）。
type ChannelModelSpec struct {
	Id              string      `json:"id"`
	Kind            string      `json:"kind"`
	Qualities       []string    `json:"qualities"`
	Duration        *V1ModelDur `json:"duration,omitempty"`
	RefImages       int64       `json:"refImages"`
	RefVideos       int64       `json:"refVideos"`
	RefAudios       int64       `json:"refAudios"`
	RefVideoSeconds int64       `json:"refVideoSeconds"`
	RefAudioSeconds int64       `json:"refAudioSeconds"`
	Alias           string      `json:"alias"`
	Imported        bool        `json:"imported"`
}

// ImportChannelModelsDto 勾选导入：models 为 FetchChannelModels 返回的子集（含 Alias）。
type ImportChannelModelsDto struct {
	Id     int64              `json:"id"`
	Models []ChannelModelSpec `json:"models"`
}

// ---- 模型 ----

// ModelPrice 单档售价：每消耗 1 上游积分收 price 积分。
type ModelPrice struct {
	Quality string `json:"quality"`
	Price   int64  `json:"price"`
}

// ModelView 模型映射行（对齐模型管理页）。
type ModelView struct {
	Id              int64        `json:"id"`
	PublicName      string       `json:"publicName"`
	UpstreamModel   string       `json:"upstreamModel"`
	Provider        string       `json:"provider"`
	ChannelName     string       `json:"channelName"`
	Kind            string       `json:"kind"`
	Qualities       []string     `json:"qualities"`
	DurationMode    string       `json:"durationMode"`
	DurationMin     int64        `json:"durationMin"`
	DurationMax     int64        `json:"durationMax"`
	DurationOptions []int64      `json:"durationOptions"`
	RefImageMax     int64        `json:"refImageMax"`
	RefVideoMax     int64        `json:"refVideoMax"`
	RefAudioMax     int64        `json:"refAudioMax"`
	RefVideoSeconds int64        `json:"refVideoSeconds"`
	RefAudioSeconds int64        `json:"refAudioSeconds"`
	Prices          []ModelPrice `json:"prices"`
	SuccessCount    int64        `json:"successCount"`
	Enabled         bool         `json:"enabled"`
}

// SaveModelDto 模型配价/上下架：prices 覆盖全档，留空档=不开放。
type SaveModelDto struct {
	Id      int64        `json:"id"`
	Prices  []ModelPrice `json:"prices"`
	Enabled bool         `json:"enabled"`
}

// ModelTestDto 后台试跑：只收提示词，走真实调度链路但不写 request_logs、
// 不计成功/失败数（并发位照常占还，凭据失效/限额照常落状态，图像成功仍消额度）。
type ModelTestDto struct {
	Id     int64  `json:"id"`
	Prompt string `json:"prompt"`
}

// ModelTestView 试跑回包：image 为本端 /v1/file 签名地址，text 为全文。
type ModelTestView struct {
	Kind       string `json:"kind"`
	Result     string `json:"result"`
	Account    string `json:"account"`
	DurationMs int64  `json:"durationMs"`
}

// ---- 令牌 ----

// TokenSaveDto 新建令牌；QuotaTotalCents=0 不限额。
type TokenSaveDto struct {
	Name            string `json:"name"`
	QuotaTotalCents int64  `json:"quotaTotalCents"`
	ExpireAt        string `json:"expireAt"` // "YYYY-MM-DD HH:MM:SS" 或空
}

// TokenCreatedView 新建回执：key 明文只出现一次。
type TokenCreatedView struct {
	Id        int64  `json:"id"`
	Key       string `json:"key"`
	Name      string `json:"name"`
	KeyPrefix string `json:"keyPrefix"`
}

type TokenToggleDto struct {
	Id      int64 `json:"id"`
	Enabled bool  `json:"enabled"`
}

type TokenDeleteDto struct {
	Id int64 `json:"id"`
}

// ---- 日志 ----

type LogListDto struct {
	Page int64 `json:"page"`
	Size int64 `json:"size"`
}

type LogListView struct {
	Total int64     `json:"total"`
	Items []LogView `json:"items"`
}

// ---- 账号池（凭据型 provider_accounts，对齐老 vivid 账号池契约）----

// AccountView 账号池行：字段名与前端 AccountsView 一致。
type AccountView struct {
	Id              int64  `json:"id"`
	Name            string `json:"name"`
	Provider        string `json:"provider"`
	Weight          int64  `json:"weight"`
	Concurrency     int64  `json:"concurrency"`
	RunningCount    int64  `json:"runningCount"`
	SuccessCount    int64  `json:"successCount"`
	FailedCount     int64  `json:"failedCount"`
	Status          string `json:"status"` // importing/normal/failed/limited
	Note            string `json:"note"`
	Active          bool   `json:"active"`
	PointsRemaining *int64 `json:"pointsRemaining"`
	QuotaRemaining  *int64 `json:"quotaRemaining"`
	QuotaResetAt    *int64 `json:"quotaResetAt"`
	CreatedAt       int64  `json:"createdAt"`
	LastUsedAt      int64  `json:"lastUsedAt"`
}

// AccountListDto adminList 过滤；可省略字段一律指针（fun 约束）。
type AccountListDto struct {
	Provider *string `json:"provider"`
	Search   *string `json:"search"`
	Status   *string `json:"status"`
	Page     *int64  `json:"page"`
	PageSize *int64  `json:"pageSize"`
}

type AccountListView struct {
	Total    int64         `json:"total"`
	Accounts []AccountView `json:"accounts"`
}

// AccountAddDto 批量导入：credentials 多行凭据（识别/去重后端兜底）。
type AccountAddDto struct {
	Provider    string  `json:"provider"`
	Name        *string `json:"name"`
	Credentials string  `json:"credentials"`
	Weight      int64   `json:"weight"`
	Concurrency int64   `json:"concurrency"`
}

type AccountAddView struct {
	Imported int64         `json:"imported"`
	Skipped  int64         `json:"skipped"`
	Accounts []AccountView `json:"accounts"`
}

type AccountUpdateDto struct {
	Id          int64   `json:"id"`
	Name        *string `json:"name"`
	Weight      *int64  `json:"weight"`
	Concurrency *int64  `json:"concurrency"`
}

type AccountToggleDto struct {
	Id     int64 `json:"id"`
	Active bool  `json:"active"`
}

type AccountDeleteDto struct {
	Id int64 `json:"id"`
}

type AccountDeleteBatchDto struct {
	Ids []int64 `json:"ids"`
}

type AccountDeleteBatchView struct {
	Message string `json:"message"`
}

// ---- 上游代理 ----

// ProxyConfigView 当前生效的代理规格（settings > env）。
type ProxyConfigView struct {
	Proxy   string `json:"proxy"`
	Extract bool   `json:"extract"` // 保留字段，恒 false
}

type SaveProxyDto struct {
	Proxy string `json:"proxy"` // 空 = 直连（回退 env）
}

// TestProxyDto 代理拨测；proxy 省略 = 测当前生效配置，传空串 = 测直连。
type TestProxyDto struct {
	Proxy *string `json:"proxy"`
}

type ProxyTestView struct {
	Spec      string `json:"spec"`     // 生效规格
	Resolved  string `json:"resolved"` // 提取模式解析出的实际代理地址
	ExitIP    string `json:"exitIp"`
	LatencyMs int64  `json:"latencyMs"`
}

// ---- 用户 ----

// UserView 管理账号列表项（本系统只有管理员，无 C 端用户）。
type UserView struct {
	Id        int64  `json:"id"`
	Username  string `json:"username"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"createdAt"`
}

// ---- 授权卡密 ----

// LicenseStatusView 授权状态:licensed=false 时前端切激活界面。
type LicenseStatusView struct {
	Licensed  bool   `json:"licensed"`
	Msg       string `json:"msg"`
	Domain    string `json:"domain"`
	ExpiresAt int64  `json:"expiresAt"`
	Card      string `json:"card"`
	AppID     string `json:"appid"`
	CheckedAt int64  `json:"checkedAt"`
}

// LicenseActivateDto 卡密激活:domain 可选(指针),缺省取请求 Host。
type LicenseActivateDto struct {
	Card   string  `json:"card"`
	Domain *string `json:"domain"`
}
