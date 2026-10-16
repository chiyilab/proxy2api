package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/vivid2api/backend/internal/platform"
)

// Livez 进程存活探针，不探测外部依赖。
func Livez(c *fun.RouteCtx) error {
	c.RequestCtx.SetContentType("application/json; charset=utf-8")
	c.RequestCtx.SetStatusCode(http.StatusOK)
	c.RequestCtx.WriteString(`{"status":"ok"}`)
	return nil
}

// Readyz 就绪探针：配置了对象存储时逐桶 HeadBucket，未配置视为就绪。
func Readyz(rustfs *platform.RustFS) fun.RouteHandler {
	return func(c *fun.RouteCtx) error {
		if rustfs != nil && rustfs.Available() {
			ctx, cancel := context.WithTimeout(c.RequestCtx, 3*time.Second)
			defer cancel()
			if err := rustfs.CheckBuckets(ctx); err != nil {
				c.RequestCtx.SetContentType("application/json; charset=utf-8")
				c.RequestCtx.SetStatusCode(http.StatusServiceUnavailable)
				c.RequestCtx.WriteString(`{"status":"not ready","reason":"` + err.Error() + `"}`) //nolint:errcheck
				return nil
			}
		}
		c.RequestCtx.SetContentType("application/json; charset=utf-8")
		c.RequestCtx.SetStatusCode(http.StatusOK)
		c.RequestCtx.WriteString(`{"status":"ok"}`) //nolint:errcheck
		return nil
	}
}
