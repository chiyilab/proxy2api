package adobe

import (
	"math/rand"
	"strings"
)

type modelSpec struct {
	UpstreamModelID      string
	UpstreamModelVersion string
}

// ResolveModelSpec 把 vivid2api models 表的 upstream_model 解析成 Adobe 上游
// (modelId, modelVersion)。都走 firefly-3p 的 gpt-image 通道;上游 version
// 命名规则照 adobe2api-plus 抓包:gpt-image-2 的 version 就是 "2",
// 2.5-flare 沿用 image2api 验证过的 "gpt-image-2.5-flare"。
func ResolveModelSpec(modelID string) modelSpec {
	v := defaultString(modelID, "gpt-image-2.5-flare")
	if v == "gpt-image-2" {
		v = "2"
	}
	// 探测用:id@ver 直传,如 flux@fluxPro / gpt-image@flux
	if i := strings.IndexByte(v, '@'); i > 0 {
		return modelSpec{UpstreamModelID: v[:i], UpstreamModelVersion: v[i+1:]}
	}
	return modelSpec{UpstreamModelID: "gpt-image", UpstreamModelVersion: v}
}

// gptImageSize 档位→比例→像素。上游只认 1K/2K/4K 三档。
var gptImageSize = map[string]map[string][2]int{
	"1K": {"1:1": {1024, 1024}, "5:4": {1120, 896}, "9:16": {720, 1280}, "21:9": {1456, 624}, "16:9": {1280, 720}, "4:3": {1152, 864}, "3:2": {1248, 832}, "4:5": {896, 1120}, "3:4": {864, 1152}, "2:3": {832, 1248}},
	"2K": {"1:1": {2048, 2048}, "5:4": {2240, 1792}, "9:16": {1440, 2560}, "21:9": {3024, 1296}, "16:9": {2560, 1440}, "4:3": {2304, 1728}, "3:2": {2496, 1664}, "4:5": {1792, 2240}, "3:4": {1728, 2304}, "2:3": {1664, 2496}},
	"4K": {"1:1": {2880, 2880}, "5:4": {3200, 2560}, "9:16": {2160, 3840}, "21:9": {3696, 1584}, "16:9": {3840, 2160}, "4:3": {3264, 2448}, "3:2": {3504, 2336}, "4:5": {2560, 3200}, "3:4": {2448, 3264}, "2:3": {2336, 3504}},
}

// BuildImagePayloadCandidates 组 firefly-3p gpt-image 提交体。首选按档位+比例
// 显式给 modelSpecificPayload.size="WxH"（真实浏览器形态），兜底再给 "auto"：
// 个别档位/比例组合上游不认时可降级重试。不带参考图顶层 size /
// outputResolution（实测会 403）。
func BuildImagePayloadCandidates(modelID, prompt, aspectRatio, outputResolution string, blobIDs []string) []map[string]any {
	spec := ResolveModelSpec(modelID)
	ratio := defaultString(aspectRatio, "1:1")
	resolution := strings.ToUpper(defaultString(outputResolution, "2K"))
	size := getSize(gptImageSize, resolution, ratio, "1:1")

	// 浏览器成功出 2.5-flare 的原报文：modelSpecificPayload={"size":"auto"}，
	// 且没有顶层 size。这条置顶——之前一直先发顶层 size + 空 modelSpecificPayload，
	// 和浏览器真实请求不是同一个形态。
	autoSize := map[string]any{
		"modelId":              spec.UpstreamModelID,
		"modelVersion":         spec.UpstreamModelVersion,
		"n":                    1,
		"prompt":               prompt,
		"seeds":                []int{rand.Intn(999999)},
		"output":               map[string]any{"storeInputs": true},
		"referenceBlobs":       []any{},
		"generationMetadata":   map[string]any{"module": "text2image", "submodule": "ff-image-generate"},
		"modelSpecificPayload": map[string]any{"size": "auto"},
		"generationSettings":   map[string]any{"detailLevel": 3},
		"caiClaimVersion":      2,
	}

	// 真实浏览器 200 报文:modelSpecificPayload 空对象 + 顶层 size:{width,height}
	// 像素尺寸由档位表给(1K/2K/4K × 比例)
	base := map[string]any{
		"modelId":              spec.UpstreamModelID,
		"modelVersion":         spec.UpstreamModelVersion,
		"n":                    1,
		"prompt":               prompt,
		"seeds":                []int{rand.Intn(999999)},
		"output":               map[string]any{"storeInputs": true},
		"referenceBlobs":       []any{},
		"generationMetadata":   map[string]any{"module": "text2image", "submodule": "ff-image-generate"},
		"modelSpecificPayload": map[string]any{},
		"generationSettings":   map[string]any{"detailLevel": 3},
		"size":                 map[string]int{"width": size[0], "height": size[1]},
		"caiClaimVersion":      2,
	}
	auto := cloneMap(base)
	auto["seeds"] = []int{rand.Intn(999999)}
	if len(blobIDs) == 0 {
		return []map[string]any{autoSize, base, auto}
	}
	subjectAutoSize := cloneMap(autoSize)
	subjectAutoSize["referenceBlobs"] = blobRefs(blobIDs, "subject")
	subjectAutoSize["seeds"] = []int{rand.Intn(999999)}
	subject := cloneMap(base)
	subject["referenceBlobs"] = blobRefs(blobIDs, "subject")
	subjectAuto := cloneMap(subject)
	subjectAuto["modelSpecificPayload"] = map[string]any{"size": "auto"}
	subjectAuto["seeds"] = []int{rand.Intn(999999)}
	return []map[string]any{subjectAutoSize, subject, subjectAuto}
}

func getSize(table map[string]map[string][2]int, resolution, ratio, fallbackRatio string) [2]int {
	level := defaultString(resolution, "2K")
	levelTable, ok := table[level]
	if !ok {
		levelTable = table["2K"]
	}
	size, ok := levelTable[ratio]
	if !ok {
		size = levelTable[fallbackRatio]
	}
	return size
}

func sizeString(size [2]int) string {
	return itoa(size[0]) + "x" + itoa(size[1])
}

func blobRefs(ids []string, usage string) []any {
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, map[string]any{"id": id, "usage": usage})
	}
	return out
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
