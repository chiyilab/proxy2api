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
)

// mustWired 装配失败即退出:基础设施缺一不可,粘性错误由 fun 容器返回。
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

	// /v1 上游协议面：OpenAI 原生 Images 接口（generations / edits）。
	db := mustWired(fun.Wired[platform.DB]())
	// 落库数据加密密钥：独立于 JWT_SECRET，未配置时持久化到 settings，
	// 否则重启换密钥、已存账号凭据全部解不开。
	cfg.DataSecret = service.ResolveDataSecret(db.Q, cfg)
	// 注册机内存态不落库：重启后把中断的“注册中”邮箱恢复为可注册。
	service.RecoverOutlookJobs(db)
	// 上次进程被 OOM/强杀时 running 日志行没写终态，启动清一遍。
	service.RecoverRequestLogs(db)
	service.RecoverRunningCounts(db)
	v1h := &handler.V1{
		Q:   db.Q,
		Cfg: mustWired(fun.Wired[config.Config]()),
	}
	if err := handler.RegisterV1Routes(f, v1h); err != nil {
		log.Fatalf("boot: bind v1 routes failed: %v", err)
	}
	if err := handler.RegisterVividRoutes(f, v1h); err != nil {
		log.Fatalf("boot: bind vivid routes failed: %v", err)
	}
	// vivid 任务单进程执行：上次进程被杀残留的 running 必然是死任务，判失败供客户端感知。
	if n, err := db.Q.SweepGenerationJobs(context.Background(), 2*time.Hour); err != nil {
		log.Printf("boot: sweep generation jobs failed: %v", err)
	} else if n > 0 {
		log.Printf("boot: swept %d stale generation jobs", n)
	}

	// 本地 blobs 兜底存储清理：图片不落盘，这里只回收旧版本遗留产物。
	// image_results 保存 base64 结果，保留 24 小时。
	// 顺带清理过期请求日志：LOG_RETENTION_DAYS 控制保留天数（默认 1 天/24 小时，≤0 不清）。
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			cutoff := time.Now().Add(-45 * time.Minute).UTC().Format("2006-01-02 15:04:05")
			_ = db.Q.DeleteBlobsBefore(context.Background(), cutoff)
			resultCutoff := time.Now().Add(-24 * time.Hour).UTC().Format("2006-01-02 15:04:05")
			_ = db.Q.DeleteImageResultsBefore(context.Background(), resultCutoff)
			_ = db.Q.DeleteGenerationJobsBefore(context.Background(), time.Now().UnixMilli())
			if cfg.LogRetentionDays > 0 {
				logCutoff := time.Now().Add(-time.Duration(cfg.LogRetentionDays) * 24 * time.Hour).UTC().Format("2006-01-02 15:04:05")
				_ = db.Q.DeleteLogsBefore(context.Background(), logCutoff)
			}
		}
	}()

	// 限额账号巡检：每分钟探测 limited 号，额度恢复自动回池
	// （对齐老 vividai maintainer 的 RunOpenAIQuotaMaintenance）。
	go service.RunQuotaMaintenance(context.Background(), db, cfg.DataSecret, "")
	// OpenAI 登录型账号：accessToken 到期前 30 分钟自动重新登录
	go service.RunOpenAITokenRefresh(context.Background(), db, cfg.DataSecret)
	// 每日调用汇总：UTC 0 点把 request_logs 聚合进 daily_stats 留档
	go service.RunDailyStatsRollup(context.Background(), db)

	addr := ":" + cfg.Port
	log.Printf("server starting on %s", addr)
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
