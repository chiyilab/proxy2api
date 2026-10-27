package dto

// FlowConfigDto 系统设置里 Flow 渠道的配置（引擎地址/密钥 + CapMonster 打码 key）。
// fun 按 Go 字段名首字母小写映射请求参数：engineUrl/engineKey/captchaKey/
// engineAdmin 必填；enginePassword 前端不传，指针允许缺省。
type FlowConfigDto struct {
	EngineUrl      string  `json:"engineUrl"`
	EngineKey      string  `json:"engineKey"`
	CaptchaKey     string  `json:"captchaKey"`
	EngineAdmin    string  `json:"engineAdmin"`
	EnginePassword *string `json:"enginePassword"`
}

// FlowConfigView 回显（密钥打码）。
type FlowConfigView struct {
	EngineURL       string `json:"engineUrl"`
	EngineKey       string `json:"engineKey"`
	CaptchaKey      string `json:"captchaKey"`
	EngineAdmin     string `json:"engineAdmin"`
	EngineReachable bool   `json:"engineReachable"`
	CaptchaPushed   bool   `json:"captchaPushed"`
	// 打码服务余额（随配置一起返回，设置页打开即可见）
	CaptchaBalance    string `json:"captchaBalance"`
	CaptchaBalanceMsg string `json:"captchaBalanceMsg"`
}

// FlowBalanceView 打码服务余额（CapMonster，USD）。
// 注意：fun 框架不支持 float64 字段（BindService 会 panic），金额用字符串传。
type FlowBalanceView struct {
	OK      bool   `json:"ok"`
	Balance string `json:"balance"`
	Msg     string `json:"msg"`
}
