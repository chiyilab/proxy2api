package util

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// 档位 + 比例 → 像素分辨率。档位约定：
//   K 档按 GPT/image2api 画布档位：1K=1024、2K=1536；4K 方形=2048
//   p 档（720p/1080p/1440p…）= 短边像素（p=逐行扫描，行业约定数字贴短边：
//     横屏是高度、竖屏是宽度，如 720p+9:16 = 720×1280）
// 比例 "w:h" 决定长边落在哪一侧；宽高均向下取偶（编码器要求被 2 整除）。

var (
	resKRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)[kK]$`)
	resPRe = regexp.MustCompile(`^(\d+)[pP]$`)
)

// Resolution 宽 × 高（像素）
type Resolution struct {
	Width  int64
	Height int64
}

func evenFloor(n float64) int64 {
	v := int64(n)
	if v < 2 {
		return 2
	}
	return v / 2 * 2
}

// ResolutionFor 档位 + 比例 → 分辨率；档位或比例无法解析返回错误。
// 例：ResolutionFor("1K", "16:9") = 1024×576；ResolutionFor("720p", "9:16") = 720×1280。
func ResolutionFor(quality, ratio string) (Resolution, error) {
	rw, rh, err := parseRatio(ratio)
	if err != nil {
		return Resolution{}, err
	}
	q := strings.TrimSpace(quality)
	landscape := rw >= rh

	if m := resKRe.FindStringSubmatch(q); m != nil {
		k, perr := strconv.ParseFloat(m[1], 64)
		if perr != nil || k <= 0 {
			return Resolution{}, fmt.Errorf("档位无效: %s", quality)
		}
		long := evenFloor(1024 * k)
		if k == 2 {
			long = 1536
		} else if k == 4 {
			if rw == rh {
				long = 2048
			} else {
				long = 3840
			}
		}
		short := evenFloor(float64(long) * float64(min64(rw, rh)) / float64(max64(rw, rh)))
		if landscape {
			return Resolution{Width: long, Height: short}, nil
		}
		return Resolution{Width: short, Height: long}, nil
	}

	if m := resPRe.FindStringSubmatch(q); m != nil {
		short, perr := strconv.ParseInt(m[1], 10, 64)
		if perr != nil || short <= 0 {
			return Resolution{}, fmt.Errorf("档位无效: %s", quality)
		}
		long := evenFloor(float64(short) * float64(max64(rw, rh)) / float64(min64(rw, rh)))
		if landscape {
			return Resolution{Width: long, Height: evenFloor(float64(short))}, nil
		}
		return Resolution{Width: evenFloor(float64(short)), Height: long}, nil
	}

	return Resolution{}, fmt.Errorf("档位无效: %s（支持 1K/2K/4K… 或 480p/720p/1080p…）", quality)
}

func parseRatio(ratio string) (int64, int64, error) {
	parts := strings.Split(strings.TrimSpace(ratio), ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("比例无效: %s（须为 w:h 如 16:9）", ratio)
	}
	w, err1 := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	h, err2 := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, fmt.Errorf("比例无效: %s（须为 w:h 如 16:9）", ratio)
	}
	return w, h, nil
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
