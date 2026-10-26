package flow

import (
	"fmt"
	"strings"
)

// 对外只暴露两个模型名（和产品口径一致），内部按 时长/方向/参考图 映射到
// flow2api 的具体模型串。引擎实际可用组合（2026-10 实测 /v1/models）：
//
//	veo-3.1-fast   t2v  4/6/8s
//	veo-3.1-fast   i2v  4/6s      （单图首帧）
//	veo-3.1-fast   r2v  8s        （参考图 1–3 张）
//	omni-1.1-flash     4/6/8/10s  （文生/参考图同一模型名）
const (
	ModelVeoFast = "veo-3.1-fast"
	ModelOmni    = "veo-omni-flash"

	// MaxReferenceImages 参考图上限，引擎侧 r2v/omni 都是 3 张。
	MaxReferenceImages = 3
)

// SupportedModels 供模型表/校验使用。
func SupportedModels() []string {
	return []string{ModelVeoFast, ModelOmni}
}

// IsSupportedModel 判断是否本渠道模型。
func IsSupportedModel(model string) bool {
	switch strings.TrimSpace(model) {
	case ModelVeoFast, ModelOmni:
		return true
	}
	return false
}

// Options 一次请求的可调项。
type Options struct {
	Duration       int    // 秒：veo-3.1-fast 8；veo-omni-flash 8 或 10
	AspectRatio    string // 16:9 / 9:16，其它按 16:9 处理
	ReferenceImgs  int    // 参考图张数
}

// ResolveModel 把对外模型名 + 参数映射成 flow2api 的模型串。
func ResolveModel(model string, opts Options) (string, error) {
	orient := "landscape"
	if strings.TrimSpace(opts.AspectRatio) == "9:16" {
		orient = "portrait"
	}
	switch strings.TrimSpace(model) {
	case ModelVeoFast:
		// 只支持 8 秒（用户口径）；带参考图时 8 秒只有 r2v 通道。
		if opts.Duration != 0 && opts.Duration != 8 {
			return "", fmt.Errorf("flow: veo-3.1-fast 仅支持 8 秒（收到 %ds）", opts.Duration)
		}
		if opts.ReferenceImgs > 0 {
			if opts.ReferenceImgs > MaxReferenceImages {
				return "", fmt.Errorf("flow: 参考图最多 %d 张（收到 %d）", MaxReferenceImages, opts.ReferenceImgs)
			}
			return "veo-3.1-fast-r2v-8s-" + orient, nil
		}
		return "veo-3.1-fast-8s-" + orient, nil
	case ModelOmni:
		d := opts.Duration
		if d == 0 {
			d = 8
		}
		if d != 8 && d != 10 {
			return "", fmt.Errorf("flow: veo-omni-flash 只支持 8/10 秒（收到 %ds）", d)
		}
		if opts.ReferenceImgs > MaxReferenceImages {
			return "", fmt.Errorf("flow: 参考图最多 %d 张（收到 %d）", MaxReferenceImages, opts.ReferenceImgs)
		}
		return fmt.Sprintf("omni-1.1-flash-%ds-%s", d, orient), nil
	}
	return "", fmt.Errorf("flow: 不支持的模型 %q", model)
}
