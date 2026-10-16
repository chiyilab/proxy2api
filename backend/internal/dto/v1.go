package dto

// /v1 协议 DTO：与 vivid 上游契约同构（号池 = 对 vividai 渠道暴露的标准上游面）。

// GenerateDto /v1/generate 请求体：jobId 非空 = 断流重连模式（只等终态，不新建）。
type GenerateDto struct {
	Model    string   `json:"model"`
	Prompt   string   `json:"prompt"`
	Quality  string   `json:"quality"`
	Ratio    *string  `json:"ratio"`
	Duration *int64   `json:"duration"`
	Refs     []string `json:"refs"`
	JobId    *string  `json:"jobId"`
}

// PresignRefDto /v1/uploads 申请体：kind=image|video|audio，mime 为真实 MIME。
type PresignRefDto struct {
	Kind string `json:"kind"`
	Mime string `json:"mime"`
}

// PresignView 预签名回执：url 绑定 PUT，key 随 /v1/generate 的 refs 提交。
type PresignView struct {
	Uuid      string `json:"uuid"`
	Key       string `json:"key"`
	Url       string `json:"url"`
	ExpiresAt int64  `json:"expiresAt"`
}

// V1ModelItem /v1/models 列表项：id 为对外模型名，规格透传映射上游。
type V1ModelItem struct {
	ID              string      `json:"id"`
	Kind            string      `json:"kind"`
	Qualities       []string    `json:"qualities"`
	Duration        *V1ModelDur `json:"duration,omitempty"`
	RefImages       int64       `json:"refImages"`
	RefVideos       int64       `json:"refVideos"`
	RefAudios       int64       `json:"refAudios"`
	RefVideoSeconds int64       `json:"refVideoSeconds,omitempty"`
	RefAudioSeconds int64       `json:"refAudioSeconds,omitempty"`
}

// V1ModelDur 时长能力：fixed/options/range，图像模型缺省。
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
