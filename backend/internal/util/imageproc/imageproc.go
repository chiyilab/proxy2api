// Package imageproc 出图后处理：解码上游产物、按请求尺寸缩放、按 mask 回贴。
//
// 上游（ChatGPT 网页出图）单张约 1K；2K/4K 请求由这里的 CatmullRom
// 重采样放大到目标尺寸。这是高质量插值，不是 AI 超分：不会凭空生成细节。
package imageproc

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // 注册 webp 解码器
)

// Decode 解码 PNG/JPEG/WebP/GIF，返回图片与原始格式名。
func Decode(data []byte) (image.Image, string, error) {
	if len(data) == 0 {
		return nil, "", errors.New("图片为空")
	}
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	return img, format, nil
}

// Resize 缩放到 width×height。缩小走 CatmullRom 保细节；放大换
// ApproxBiLinear——重采样放大没有新信息，双线性近似与 CatmullRom
// 肉眼几乎无差，但快 5-10 倍，高并发下省的是整段 CPU。
func Resize(img image.Image, width, height int) image.Image {
	if width <= 0 || height <= 0 {
		return img
	}
	b := img.Bounds()
	if b.Dx() == width && b.Dy() == height {
		return img
	}
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	if width > b.Dx() || height > b.Dy() {
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	} else {
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	}
	return dst
}

// ApplyMask 把原图回贴到生成图：mask 不透明（alpha≥128）= 保留原图，
// 透明 = 采用生成结果。尺寸不一致时先把原图/蒙版缩放到生成图尺寸。
func ApplyMask(generated, original, mask image.Image) image.Image {
	if generated == nil || original == nil || mask == nil {
		return generated
	}
	w, h := generated.Bounds().Dx(), generated.Bounds().Dy()
	gen := toNRGBA(generated, w, h)
	orig := toNRGBA(Resize(original, w, h), w, h)
	m := toNRGBA(Resize(mask, w, h), w, h)

	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := y * out.Stride
		for x := 0; x < w; x++ {
			i := row + x*4
			if m.Pix[i+3] >= 128 {
				copy(out.Pix[i:i+4], orig.Pix[i:i+4])
			} else {
				copy(out.Pix[i:i+4], gen.Pix[i:i+4])
			}
		}
	}
	return out
}

func toNRGBA(img image.Image, w, h int) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Bounds().Dx() == w && n.Bounds().Dy() == h {
		return n
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), img, img.Bounds().Min, draw.Src)
	return dst
}

// Encode 按请求格式编码。WebP 没有纯 Go 编码器，回退 PNG。
// 未指定格式时：不透明图走 JPEG——大图照片内容下 PNG 编码既慢又大
// （同图 CPU 差 5-10 倍、体积差 5-10 倍）；含透明度的图保留 PNG。
func Encode(img image.Image, format string) ([]byte, string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "" {
		if HasAlpha(img) {
			f = "png"
		} else {
			f = "jpeg"
		}
	}
	switch f {
	case "jpg", "jpeg":
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "image/jpeg", nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/png", nil
}

// HasAlpha 判断图片是否含非完全透明像素之外的真实透明度，
// 用于默认编码格式选择（有 alpha → PNG）。
func HasAlpha(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok && o.Opaque() {
		return false
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 0xffff {
				return true
			}
		}
	}
	return false
}
