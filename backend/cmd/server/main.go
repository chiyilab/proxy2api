package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/vivid2api/backend/internal/browserx"
	"github.com/cyi-cc/vivid2api/backend/internal/config"
	"github.com/cyi-cc/vivid2api/backend/internal/handler"
	"github.com/cyi-cc/vivid2api/backend/internal/platform"
	"github.com/cyi-cc/vivid2api/backend/internal/service"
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
	// /v1/upload 参考图中转可能几十 MB,fasthttp 默认 4MB 会砍断
	f.SetBodyLimit(64 << 20)

	for _, binding := range []error{
		f.BindGuard(&service.AuthGuard{}),
		f.BindService(&service.AuthSvc{}),
		f.BindService(&service.DashboardSvc{}),
		f.BindService(&service.AccountSvc{}),
		f.BindService(&service.ChannelSvc{}),
		f.BindService(&service.TokenSvc{}),
		f.BindService(&service.ModelSvc{}),
		f.BindService(&service.LogSvc{}),
		f.BindService(&service.UserSvc{}),
		f.BindService(&service.SystemSvc{}),
		f.BindService(&service.FlowSvc{}),
		f.BindService(&service.LicenseSvc{}),
	} {
		if binding != nil {
			log.Fatal(binding)
		}
	}

	mustBindRoute(f, "GET", "/livez", handler.Livez)
	mustBindRoute(f, "GET", "/healthz", handler.Livez)
	mustBindRoute(f, "GET", "/readyz", handler.Readyz())

	// /v1 上游协议面：号池对 vividai 渠道暴露的接入点（uploads/models/balance/generate）。
	db := mustWired(fun.Wired[platform.DB]())
	// 落库数据加密密钥：独立于 JWT_SECRET，未配置时持久化到 settings，
	// 否则重启换密钥、已存账号凭据全部解不开。
	cfg.DataSecret = service.ResolveDataSecret(db.Q, cfg)
	// 授权卡密复查循环:5s 一次,未激活时整站拒用(守卫+/v1 共用 Licensed())
	service.StartLicenseLoop(db)
	if err := handler.RegisterV1Routes(f, &handler.V1{
		Q:   db.Q,
		Up:  mustWired(fun.Wired[service.UpstreamClient]()),
		Cfg: mustWired(fun.Wired[config.Config]()),
	}); err != nil {
		log.Fatalf("boot: bind v1 routes failed: %v", err)
	}

	// 本地 blobs 兜底存储清理：产物/参考图签名链接 30 分钟有效
	// （对齐 vivid presignTTL），实体多留 15 分钟宽限后回收。
	// 顺带清理过期请求日志：LOG_RETENTION_DAYS 控制保留天数（默认 3 天，≤0 不清）。
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			cutoff := time.Now().Add(-45 * time.Minute).UTC().Format("2006-01-02 15:04:05")
			_ = db.Q.DeleteBlobsBefore(context.Background(), cutoff)
			if cfg.LogRetentionDays > 0 {
				logCutoff := time.Now().AddDate(0, 0, -cfg.LogRetentionDays).UTC().Format("2006-01-02 15:04:05")
				_ = db.Q.DeleteLogsBefore(context.Background(), logCutoff)
			}
		}
	}()

	// 限额账号巡检：每分钟探测 limited 号，额度恢复自动回池
	// （对齐老 vividai maintainer 的 RunOpenAIQuotaMaintenance）。
	go service.RunQuotaMaintenance(context.Background(), db, cfg.DataSecret, "")
	// AI Studio 巡检:limited 号过太平洋零点探测恢复;normal 号定时 cookie 续期
	go service.RunAIStudioMaintenance(context.Background(), db.Q, cfg.DataSecret)

	// 无头浏览器（rod）：启动即准备 Chromium；缺失则拒绝账号导入/模型测试。
	// 打码扩展默认用二进制内置的 CapMonster（CAPMONSTER_EXT_DIR 可覆盖）。
	browserx.Configure(
		envOr("CAPMONSTER_EXT_DIR", ""),
		envOr("FLOW_CAPMONSTER_KEY", os.Getenv("CAPMONSTER_KEY")),
		envOr("FLOW_PROXY", ""),
	)
	browserx.EnsureAsync()
	// 设置页里存过的 CapMonster key 优先于环境变量
	if v, err := db.Q.GetSetting(context.Background(), "flow_captcha_key"); err == nil && v.Value != "" {
		browserx.SetExtKey(v.Value)
	}
	// 把内置 CapMonster 扩展解到共享卷：cloakbrowser 容器从这里
	// --load-extension 加载，个别账号登录弹 reCAPTCHA 时可用它打码。
	if shareDir := envOr("FLOW_EXT_SHARE_DIR", "/app-ext"); shareDir != "" {
		if p, err := browserx.ExtractExtTo(shareDir); err != nil {
			log.Printf("ext share: %v", err)
		} else {
			log.Printf("ext shared at %s", p)
		}
	}
	// OpenAI 登录型账号：accessToken 到期前 30 分钟自动重新登录
	go service.RunOpenAITokenRefresh(context.Background(), db, cfg.DataSecret)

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

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
