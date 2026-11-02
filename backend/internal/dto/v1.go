package dto

// OpenAI Images 协议 DTO（/v1/images/generations 与 /v1/images/edits）。
// 号池对外只暴露 OpenAI 原生格式，不再维护自定义 vivid 协议。

// ImageGenerationDto POST /v1/images/generations 的 JSON 请求体。
// edits 走 multipart，同名字段由表单解析，不经过本结构。
type ImageGenerationDto struct {
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	N              int    `json:"n"`
	Size           string `json:"size"`
	ResponseFormat string `json:"response_format"` // url | b64_json
	Quality        string `json:"quality"`         // OpenAI 档位（standard/hd/high/medium/low/auto），仅校验
	OutputFormat   string `json:"output_format"`   // png | jpeg | webp（webp 回退 png）
	Background     string `json:"background"`      // transparent | opaque | auto
	User           string `json:"user"`
}

// ImageData OpenAI images 响应的单条产物。
type ImageData struct {
	URL           string `json:"url,omitempty"`
	B64JSON       string `json:"b64_json,omitempty"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
}

// ImageResponse OpenAI images 响应体。
type ImageResponse struct {
	Created int64       `json:"created"`
	Data    []ImageData `json:"data"`
	Usage   *ImageUsage `json:"usage,omitempty"`
}

// ImageUsage OpenAI images usage（上游不回 token 数，按官方公式估算）。
type ImageUsage struct {
	TotalTokens       int64                  `json:"total_tokens"`
	InputTokens       int64                  `json:"input_tokens"`
	OutputTokens      int64                  `json:"output_tokens"`
	InputTokensDetail ImageInputTokenDetails `json:"input_tokens_details"`
}

// ImageInputTokenDetails usage.input_tokens_details。
type ImageInputTokenDetails struct {
	TextTokens  int64 `json:"text_tokens"`
	ImageTokens int64 `json:"image_tokens"`
}

// ModelObject /v1/models 列表项（OpenAI 原生格式）。
type ModelObject struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

// ModelList /v1/models 响应体。
type ModelList struct {
	Object string        `json:"object"`
	Data   []ModelObject `json:"data"`
}

// V1ModelDur 上游规格里的时长能力（管理端模型规格复用，不再对外暴露）。
type V1ModelDur struct {
	Mode    string  `json:"mode"`
	Seconds int64   `json:"seconds,omitempty"`
	Min     int64   `json:"min,omitempty"`
	Max     int64   `json:"max,omitempty"`
	Options []int64 `json:"options,omitempty"`
}

// ---- provider 内部产物（chatgpt 客户端回包类型，不走 fun 绑定）----

// GeneratedResult provider 产物的内部表示。
type GeneratedResult struct {
	Data            []byte
	ContentType     string
	URL             string
	UpstreamID      string
	PointsRemaining *int64
	DailyRemaining  *int32
}

// RefData 参考素材原始字节。
type RefData struct {
	Data []byte
	MIME string
	Key  string
}
