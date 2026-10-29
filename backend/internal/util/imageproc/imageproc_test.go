package imageproc

import (
	"image"
	"image/color"
	"testing"
)

func TestResizeAndEncode(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})

	big := Resize(src, 16, 24)
	if b := big.Bounds(); b.Dx() != 16 || b.Dy() != 24 {
		t.Fatalf("resize bounds = %v", b)
	}

	for _, format := range []string{"png", "jpeg", "webp"} {
		data, mime, err := Encode(big, format)
		if err != nil {
			t.Fatalf("encode %s: %v", format, err)
		}
		if len(data) == 0 {
			t.Fatalf("encode %s: empty", format)
		}
		if _, _, err := Decode(data); err != nil {
			t.Fatalf("decode %s (%s): %v", format, mime, err)
		}
	}
}

func TestApplyMaskKeepsOriginal(t *testing.T) {
	gen := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	gen.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	gen.SetNRGBA(1, 0, color.NRGBA{R: 255, A: 255})

	orig := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	orig.SetNRGBA(0, 0, color.NRGBA{B: 255, A: 255})
	orig.SetNRGBA(1, 0, color.NRGBA{B: 255, A: 255})

	mask := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	mask.SetNRGBA(0, 0, color.NRGBA{A: 255}) // 不透明 = 保留原图
	mask.SetNRGBA(1, 0, color.NRGBA{A: 0})   // 透明 = 采用生成图

	out := ApplyMask(gen, orig, mask).(*image.NRGBA)
	if r, _, _, _ := out.At(0, 0).RGBA(); r != 0 {
		t.Fatalf("masked pixel should be original blue, got red=%d", r)
	}
	if r, _, _, _ := out.At(1, 0).RGBA(); r == 0 {
		t.Fatalf("unmasked pixel should be generated red")
	}
}
