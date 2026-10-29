// web.go 打包模式:把 frontend/dist 嵌进二进制,与 /cell、/v1 同端口直出。
// dist 由 deploy/build-one.ps1 在构建前从 frontend/dist 拷贝生成,不入库。
package web

import (
	"embed"
	"errors"
	"io/fs"
	"path"
	"strings"

	"github.com/cyi-cc/fun"
)

//go:embed all:dist
var distFS embed.FS

const indexFile = "dist/index.html"

var mimeTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".webp":  "image/webp",
	".gif":   "image/gif",
	".ico":   "image/x-icon",
	".json":  "application/json; charset=utf-8",
	".txt":   "text/plain; charset=utf-8",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".mp4":   "video/mp4",
	".webm":  "video/webm",
}

// spaRoutes 前端 router 的具名页面路径:命中不了 dist 文件时回退 index.html。
// 与 frontend/src/router/index.ts 的路由表保持同步。
var spaRoutes = []string{
	"/login", "/dashboard", "/pool", "/outlooks", "/models", "/logs", "/settings",
}

// Serve 静态处理器:路径命中 dist 文件直接吐;未命中回退 index.html(SPA 路由)。
func Serve(c *fun.RouteCtx) error {
	rc := c.RequestCtx
	p := path.Clean("/" + strings.TrimPrefix(string(rc.Path()), "/"))
	file := "dist" + p
	data, err := fs.ReadFile(distFS, file)
	if err != nil {
		// SPA 回退:未命中文件一律给 index.html(仅绑定了已知路由,不会拦截 API)
		data, err = fs.ReadFile(distFS, indexFile)
		if err != nil {
			return err
		}
		file = indexFile
	}
	ct := mimeTypes[path.Ext(file)]
	if ct == "" {
		ct = "application/octet-stream"
	}
	rc.Response.Header.SetContentType(ct)
	if strings.HasPrefix(file, "dist/assets/") {
		rc.Response.Header.Set("Cache-Control", "public, max-age=604800, immutable")
	}
	_, _ = rc.Write(data)
	return nil
}

// Bind 挂载内嵌前端:逐个文件精确绑定(保证静态资源可直出),
// 再加 SPA 具名路由兜底。/cell、/v1/* 等 API 路由不受影响。
func Bind(f *fun.Fun) error {
	err := fs.WalkDir(distFS, "dist", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		urlPath := "/" + strings.TrimPrefix(p, "dist/")
		if err := f.BindRoute("GET", urlPath, Serve); err != nil {
			return err
		}
		if urlPath == "/index.html" {
			if err := f.BindRoute("GET", "/", Serve); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, r := range spaRoutes {
		if err := f.BindRoute("GET", r, Serve); err != nil {
			return err
		}
	}
	return nil
}

// Check embed 构建期校验:dist 目录必须存在且含 index.html。
func Check() error {
	if _, err := fs.ReadFile(distFS, indexFile); err != nil {
		return errors.New("web: 未找到内嵌 frontend/dist——先跑 deploy/build-one.ps1 生成")
	}
	return nil
}
