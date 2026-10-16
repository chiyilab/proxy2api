package dto

// 管理后台会话 DTO。

// LoginDto 登录请求：单管理员制，只要密码。
type LoginDto struct {
	Password string
}

// SessionView 登录态视图：token 明文只在这一个回执里出现一次，
// 后续请求经 state.token 携带；库里只存 sha256。
type SessionView struct {
	Token     string `json:"token"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	ExpiresAt string `json:"expiresAt"`
}

// ChangePasswordDto 修改管理密码：先校验旧密码。
type ChangePasswordDto struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// ---- 接入密钥（单令牌制）----

// TokenDefaultView 接入密钥当前态：exists=false 引导生成。
type TokenDefaultView struct {
	Exists    bool   `json:"exists"`
	Id        int64  `json:"id"`
	Name      string `json:"name"`
	KeyPrefix string `json:"keyPrefix"`
	Enabled   bool   `json:"enabled"`
	CreatedAt int64  `json:"createdAt"`
}

// ---- 系统信息 ----

// SystemInfoView 系统设置页的服务信息卡。
type SystemInfoView struct {
	Storage   string `json:"storage"` // rustfs | sqlite
	Models    int64  `json:"models"`
	Accounts  int64  `json:"accounts"`
	Version   string `json:"version"`
	StartedAt string `json:"startedAt"`
}
