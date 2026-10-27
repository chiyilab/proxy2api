package browserx

import (
	"archive/tar"
	"compress/gzip"
	"embed"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// 内置的 CapMonster Cloud 扩展（tar.gz），用于：
//   - 本地 Chromium 路径：直接加载
//   - CloakBrowser 路径：解到共享卷，由 cloak 容器 --load-extension 加载
//
//go:embed assets/capext.tgz
var extAssets embed.FS

// ExtractExtTo 把内置扩展解压到 dir/capext（已存在则跳过），返回扩展目录。
// 供容器启动时写入共享卷，让外部浏览器（CloakBrowser）也能加载。
func ExtractExtTo(dir string) (string, error) {
	target := filepath.Join(dir, "capext")
	if _, err := os.Stat(filepath.Join(target, "manifest.json")); err == nil {
		return target, nil
	}
	raw, err := extAssets.ReadFile("assets/capext.tgz")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", err
	}
	if err := untarGzTo(raw, dir); err != nil {
		return "", err
	}
	return target, nil
}

func untarGzTo(raw []byte, dst string) error {
	gz, err := gzip.NewReader(strings.NewReader(string(raw)))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(hdr.Name)
		if strings.HasPrefix(name, "..") || filepath.IsAbs(name) {
			continue
		}
		targetPath := filepath.Join(dst, name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(targetPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			f.Close()
		}
	}
}
