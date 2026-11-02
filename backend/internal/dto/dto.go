package dto

// RPC 视图约定：fun 不支持 float64——金额一律"分"(int64)，
// 比率一律"基点"(1/100%，int64)。DB 里是 REAL，服务层负责换算。

// TokenView 令牌管理列表项
type TokenView struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	KeyPrefix       string `json:"keyPrefix"`
	QuotaTotalCents int64  `json:"quotaTotalCents"`
	QuotaUsedCents  int64  `json:"quotaUsedCents"`
	ExpireAt        string `json:"expireAt"`
	Enabled         bool   `json:"enabled"`
	CreatedAt       int64  `json:"createdAt"` // Unix 秒
}

// LogView 调用日志列表项
type LogView struct {
	ID          int64  `json:"id"`
	CreatedAt   string `json:"createdAt"`
	TokenName   string `json:"tokenName"`
	AccountName string `json:"accountName"`
	UpstreamURL string `json:"upstreamUrl"`
	Model       string `json:"model"`
	Prompt      string `json:"prompt"`
	Params      string `json:"params"`
	DurationMs  int64  `json:"durationMs"`
	Status      string `json:"status"`
	ClientIP    string `json:"clientIp"`
	Error       string `json:"error"`
}

// DashboardStatsView 仪表盘顶部统计卡
type DashboardStatsView struct {
	TodayCalls     int64 `json:"todayCalls"`
	TodayFailed    int64 `json:"todayFailed"`
	FailureRateBp  int64 `json:"failureRateBp"`
	ActiveAccounts int64 `json:"activeAccounts"`
	TotalAccounts  int64 `json:"totalAccounts"`
	QuotaRemaining int64 `json:"quotaRemaining"`
	// QuotaKnown/QuotaUnknown：可用账号里已探测到额度 / 额度未知的数量。
	// 上游没返回 image_gen 桶时 quota_remaining 为 NULL，不能当成 0。
	QuotaKnown    int64 `json:"quotaKnown"`
	QuotaUnknown  int64 `json:"quotaUnknown"`
	ModelCount    int64 `json:"modelCount"`
	EnabledModels int64 `json:"enabledModels"`
	// RunningTasks 当前在飞生成请求数；PostprocInflight/Cap 后处理
	// 在飞数与内存自适应槽位上限。
	RunningTasks     int64 `json:"runningTasks"`
	PostprocInflight int64 `json:"postprocInflight"`
	PostprocCap      int64 `json:"postprocCap"`
	// CPU 使用率（100=单核打满，1600=16 核全满）与容器内存用量/上限（字节）。
	CPUPercent   int64  `json:"cpuPercent"`
	MemUsedBytes uint64 `json:"memUsedBytes"`
	MemMaxBytes  uint64 `json:"memMaxBytes"`
}

// DailyStatView 单日调用汇总（UTC 整天，daily_stats 留档行）。
type DailyStatView struct {
	Day       string `json:"day"`
	Calls     int64  `json:"calls"`
	Succeeded int64  `json:"succeeded"`
	Failed    int64  `json:"failed"`
}
