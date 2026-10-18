package handler

import (
	"net/http"

	"github.com/cyi-cc/fun"
)

// Livez 进程存活探针，不探测外部依赖。
func Livez(c *fun.RouteCtx) error {
	c.RequestCtx.SetContentType("application/json; charset=utf-8")
	c.RequestCtx.SetStatusCode(http.StatusOK)
	c.RequestCtx.WriteString(`{"status":"ok"}`)
	return nil
}

// Readyz 就绪探针：存储为本端 blobs，无外部依赖，恒就绪。
func Readyz() fun.RouteHandler {
	return func(c *fun.RouteCtx) error {
		c.RequestCtx.SetContentType("application/json; charset=utf-8")
		c.RequestCtx.SetStatusCode(http.StatusOK)
		c.RequestCtx.WriteString(`{"status":"ok"}`) //nolint:errcheck
		return nil
	}
}
