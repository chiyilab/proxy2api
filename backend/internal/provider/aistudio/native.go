package aistudio

import (
	"errors"
	"io"
	"net/http"
)

// 以下类型/常量对齐上游 internal/camoufoxnative，纯 Go WAA runtime 只需要这一小撮。

var (
	ErrAuthenticationRequired = errors.New("认证失效")
	ErrInvalidArgument        = errors.New("AI Studio 请求参数无效")
)

type StartupStage string

const (
	StartupPreparingBrowser StartupStage = "preparing_browser"
	StartupLoadingAIStudio  StartupStage = "loading_aistudio"
	StartupLocatingWAA      StartupStage = "locating_waa"
	StartupBootstrappingWAA StartupStage = "bootstrapping_waa"
)

type Options struct {
	StorageStatePath string
	Model            string
	BootstrapPrompt  string
	Locale           string
	Timezone         string
	Proxy            string
	TemporaryChat    bool
	StartupProgress  func(StartupStage)
	// 直接注入 storage state JSON（DB 凭据场景，不必落盘）
	StorageStateJSON string
	// 工作目录：指纹文件与 WAA 解释器缓存所在目录
	WorkDir string
}

func (options Options) reportStartup(stage StartupStage) {
	if options.StartupProgress != nil {
		options.StartupProgress(stage)
	}
}

type State struct {
	PID       int
	PageURL   string
	UserAgent string
	Platform  string
	Timezone  string
	Headers   http.Header
}

type ProtectedResponse struct {
	StatusCode int
	Header     http.Header
	Body       io.ReadCloser
}
