// one 打包模式入口:单二进制 = 后端 API + 内嵌前端。
// 与 cmd/server 同一套服务接线,额外把 frontend/dist 嵌进镜像,
// GET / 直出静态,SPA 具名路由回退 index.html——不再依赖 nginx 分静态。
//
// 构建(linux/amd64,走 deploy/build-one.ps1 一并完成):
//
//	cd frontend && npm run build
//	robocopy frontend/dist backend/internal/web/dist /MIR
//	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-s -w" -o proxy2api ./cmd/one
//
// 运行:PORT=8080 SQLITE_PATH=/data/proxy2api.db ./proxy2api
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/handler"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/service"
	"github.com/cyi-cc/proxy2api/backend/internal/web"
)

func mustWired[T any](v *T, err error) *T {
	if err != nil {
		log.Fatalf("boot: wired %T failed: %v", v, err)
	}
	return v
}

func mustBindRoute(f *fun.Fun, method, path string, h fun.RouteHandler) {
	if err := f.BindRoute(method, path, h); err != nil {
		log.Fatalf("boot: bind route %s %s failed: %v", method, path, err)
	}
}

func main() {
	if err := web.Check(); err != nil {
		log.Fatalf("boot: %v", err)
	}
	cfg := mustWired(fun.Wired[config.Config]())
	f := fun.GetFun()
	// /v1/images/edits 走 multipart 上传参考图，fasthttp 默认 4MB 会砍断
	f.SetBodyLimit(64 << 20)

	for _, binding := range []error{
		f.BindGuard(&service.AuthGuard{}),
		f.BindService(&service.AuthSvc{}),
		f.BindService(&service.DashboardSvc{}),
		f.BindService(&service.AccountSvc{}),
		f.BindService(&service.OutlookSvc{}),
		f.BindService(&service.RegSvc{}),
		f.BindService(&service.TokenSvc{}),
		f.BindService(&service.ModelSvc{}),
		f.BindService(&service.LogSvc{}),
		f.BindService(&service.UserSvc{}),
		f.BindService(&service.SystemSvc{}),
	} {
		if binding != nil {
			log.Fatal(binding)
		}
	}

	mustBindRoute(f, "GET", "/livez", handler.Livez)
	mustBindRoute(f, "GET", "/healthz", handler.Livez)
	mustBindRoute(f, "GET", "/readyz", handler.Readyz())

	db := mustWired(fun.Wired[platform.DB]())
	cfg.DataSecret = service.ResolveDataSecret(db.Q, cfg)
	service.RecoverOutlookJobs(db)
	service.RecoverRequestLogs(db)
	service.RecoverRunningCounts(db)
	if err := handler.RegisterV1Routes(f, &handler.V1{
		Q:   db.Q,
		Cfg: mustWired(fun.Wired[config.Config]()),
	}); err != nil {
		log.Fatalf("boot: bind v1 routes failed: %v", err)
	}

	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			cutoff := time.Now().Add(-45 * time.Minute).UTC().Format("2006-01-02 15:04:05")
			_ = db.Q.DeleteBlobsBefore(context.Background(), cutoff)
			taskCutoff := time.Now().Add(-24 * time.Hour).UTC().Format("2006-01-02 15:04:05")
			_ = db.Q.DeleteImageResultsBefore(context.Background(), taskCutoff)
			if cfg.LogRetentionDays > 0 {
				logCutoff := time.Now().Add(-time.Duration(cfg.LogRetentionDays) * 24 * time.Hour).UTC().Format("2006-01-02 15:04:05")
				_ = db.Q.DeleteLogsBefore(context.Background(), logCutoff)
			}
		}
	}()

	go service.RunQuotaMaintenance(context.Background(), db, cfg.DataSecret, "")
	go service.RunOpenAITokenRefresh(context.Background(), db, cfg.DataSecret)
	// 每日调用汇总：UTC 0 点把 request_logs 聚合进 daily_stats 留档
	go service.RunDailyStatsRollup(context.Background(), db)

	// 内嵌前端:dist 逐文件精确绑定 + SPA 具名路由回退。
	// 必须在服务路由之后注册,避免与 /v1/* 等 wildcard 冲突——
	// fun 的匹配顺序是精确路由优先,再按注册序匹配 wildcard。
	if err := web.Bind(f); err != nil {
		log.Fatalf("boot: bind web routes failed: %v", err)
	}

	addr := ":" + cfg.Port
	log.Printf("server(one) starting on %s", addr)
	go f.StartOn(addr)

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
	log.Println("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
