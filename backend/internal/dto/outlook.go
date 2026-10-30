package dto

// 邮箱池与注册机 DTO。

// ---- 邮箱池 ----

// OutlookImportDto 批量导入：每行 email----password----client_id----refresh_token。
type OutlookImportDto struct {
	Raw string `json:"raw"`
}

type OutlookImportView struct {
	Imported int64 `json:"imported"`
	Skipped  int64 `json:"skipped"`
}

// OutlookListDto 服务端过滤分页：Email 模糊匹配，Status 精确过滤。
type OutlookListDto struct {
	Email  *string `json:"email"`
	Status *string `json:"status"`
	Page   *int64  `json:"page"`
	Size   *int64  `json:"size"`
}

// OutlookView 邮箱池行：refreshToken 不回显，只回票据长度。
type OutlookView struct {
	Id         int64  `json:"id"`
	Email      string `json:"email"`
	Status     string `json:"status"` // verifying/active/registering/used/disabled
	Note       string `json:"note"`
	LastError  string `json:"lastError"`
	RtLen      int64  `json:"rtLen"`
	HasAccount bool   `json:"hasAccount"` // 号池里是否已有同邮箱（含裂变别名）账号
	Kind       string `json:"kind"`     // outlook / mailapi
	RegCount   int64  `json:"regCount"` // 已产出注册次数（含裂变别名）
	CreatedAt  int64  `json:"createdAt"`
	UpdatedAt  int64  `json:"updatedAt"`
}

// OutlookCounts 池内各状态计数（页面顶部概览）。
type OutlookCounts struct {
	Total       int64 `json:"total"`
	Active      int64 `json:"active"`
	Claimable   int64 `json:"claimable"` // 可领取注册（active + 可裂变 used）
	Verifying   int64 `json:"verifying"`
	Registering int64 `json:"registering"`
	Used        int64 `json:"used"`
	Disabled    int64 `json:"disabled"`
}

type OutlookListView struct {
	Items  []OutlookView `json:"items"`
	Total  int64         `json:"total"`
	Counts OutlookCounts `json:"counts"`
}

type OutlookIdDto struct {
	Id int64 `json:"id"`
}

type OutlookIdsDto struct {
	Ids []int64 `json:"ids"`
}

// OutlookVerifyManyView 批量验证结果。
type OutlookVerifyManyView struct {
	Ok   int64 `json:"ok"`
	Fail int64 `json:"fail"`
}

// OutlookMailsDto 取件列表。
type OutlookMailsDto struct {
	Id int64 `json:"id"`
}

type OutlookMailView struct {
	Id         string `json:"id"`
	From       string `json:"from"`
	FromName   string `json:"fromName"`
	Subject    string `json:"subject"`
	ReceivedAt string `json:"receivedAt"`
}

type OutlookMailsView struct {
	Items []OutlookMailView `json:"items"`
}

// OutlookBodyDto 拉某封邮件正文。
type OutlookBodyDto struct {
	Id    int64  `json:"id"`
	MsgId string `json:"msgId"`
}

type OutlookBodyView struct {
	Content string `json:"content"`
}

// ---- 注册机 ----

// RegWorkersDto 注册并发数（1..16）。
type RegWorkersDto struct {
	Workers int64 `json:"workers"`
}

// RegLogView 注册日志一行（内存环形缓冲，最多 100 条）。
type RegLogView struct {
	Time    string `json:"time"`
	Level   string `json:"level"` // info/success/warning/error
	Email   string `json:"email"`
	Message string `json:"message"`
}

// RegStatusView 注册任务状态：前端任务条 2s 轮询。
type RegStatusView struct {
	On          bool         `json:"on"`
	Stopping    bool         `json:"stopping"`
	Running     int64        `json:"running"`
	Created     int64        `json:"created"`
	Failed      int64        `json:"failed"`
	Workers     int64        `json:"workers"`
	LastErr     string       `json:"lastErr"`
	PoolTotal   int64        `json:"poolTotal"`
	PoolActive  int64        `json:"poolActive"`
	PoolUsed    int64        `json:"poolUsed"`
	PoolDisable int64        `json:"poolDisable"`
	Logs        []RegLogView `json:"logs"`
}
