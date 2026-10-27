package browserx

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// CapMonster Cloud 扩展打包进二进制：运行时解包到缓存目录再交给 Chrome 加载，
// 这样部署时不需要额外文件（CAPMONSTER_EXT_DIR 可覆盖）。
//
//go:embed assets/capext.tgz
var extFS embed.FS

var (
	extOnce sync.Once
	extPath string
	extErr  error
)

// EmbeddedExtDir 解包内置扩展到缓存目录并返回路径。
func EmbeddedExtDir() (string, error) {
	extOnce.Do(func() {
		raw, err := extFS.ReadFile("assets/capext.tgz")
		if err != nil {
			extErr = err
			return
		}
		sum := sha256.Sum256(raw)
		base := filepath.Join(os.TempDir(), "vivid2api-ext-"+hex.EncodeToString(sum[:6]))
		marker := filepath.Join(base, ".ok")
		if _, err := os.Stat(marker); err == nil {
			extPath = filepath.Join(base, "capext")
			return
		}
		if err := os.MkdirAll(base, 0o755); err != nil {
			extErr = err
			return
		}
		if err := untarGz(raw, base); err != nil {
			extErr = err
			return
		}
		_ = os.WriteFile(marker, []byte("ok"), 0o644)
		dir := filepath.Join(base, "capext")
		if _, statErr := os.Stat(filepath.Join(dir, "manifest.json")); statErr != nil {
			extErr = fmt.Errorf("browserx: 内置扩展解包异常: %w", statErr)
			return
		}
		extPath = dir
	})
	return extPath, extErr
}

func untarGz(raw []byte, dst string) error {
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
		target := filepath.Join(dst, name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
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
