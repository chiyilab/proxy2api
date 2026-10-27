package browserx

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/go-rod/rod/lib/launcher"
)

// downloadBrowser 下载/校验 Chromium：rod 的 Get() 只要目录存在就返回路径，
// 下载中断会留下“有目录没二进制”的残骸，这里必须校验文件真实存在。
func downloadBrowser(l *launcher.Browser) (string, error) {
	bin, err := l.Get()
	if err != nil {
		return "", err
	}
	if _, serr := os.Stat(bin); serr == nil {
		return bin, nil
	}
	// 删残骸重下一次
	_ = os.RemoveAll(filepath.Dir(bin))
	l2 := launcher.NewBrowser()
	bin2, err2 := l2.Get()
	if err2 != nil {
		return "", err2
	}
	if _, serr := os.Stat(bin2); serr != nil {
		entries, _ := os.ReadDir(filepath.Dir(bin2))
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return "", fmt.Errorf("browserx: 浏览器下载不完整（缺 %s，目录内容 %v）", bin2, names)
	}
	return bin2, nil
}
