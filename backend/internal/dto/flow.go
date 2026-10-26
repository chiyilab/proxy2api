package dto

// FlowConfigDto 系统设置里 Flow 渠道的配置（引擎地址/密钥 + CapMonster 打码 key）。
type FlowConfigDto struct {
	EngineURL    string `json:"engineUrl"`
	EngineKey    string `json:"engineKey"`
	CaptchaKey   string `json:"captchaKey"`
	EngineAdmin  string `json:"engineAdmin"`
	EnginePasswd string `json:"enginePassword"`
}

// FlowConfigView 回显（密钥打码）。
type FlowConfigView struct {
	EngineURL      string `json:"engineUrl"`
	EngineKey      string `json:"engineKey"`
	CaptchaKey     string `json:"captchaKey"`
	EngineAdmin    string `json:"engineAdmin"`
	EngineReachable bool  `json:"engineReachable"`
	CaptchaPushed  bool   `json:"captchaPushed"`
}
