package service

import (
	"context"
	"log"
	"time"

	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// RunDailyStatsRollup 每日调用汇总：启动先补一遍（进程错过 0 点不打紧，
// 日志里覆盖到的天数照样回填），之后每个 UTC 0 点把 request_logs 按天
// 聚合 upsert 进 daily_stats。原始日志按 LOG_RETENTION_DAYS 定期清理，
// 汇总表永久留档；统计口径与仪表盘「今日」一致，都是 UTC 整天。
func RunDailyStatsRollup(ctx context.Context, db *platform.DB) {
	refreshDailyStats(db)
	for {
		next := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		t := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
			refreshDailyStats(db)
		}
	}
}

// refreshDailyStats 全量重算日志覆盖到的每一天再 upsert：
// 单日日志量有限（保留期也就几天），全量比记水位线简单，还扛中途重启。
func refreshDailyStats(db *platform.DB) {
	ctx := context.Background()
	rows, err := db.Q.AggregateDailyStats(ctx)
	if err != nil {
		log.Printf("daily stats aggregate failed: %v", err)
		return
	}
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	for _, r := range rows {
		if err := db.Q.UpsertDailyStat(ctx, store.UpsertDailyStatParams{
			Day: r.Day, Calls: r.Calls, Succeeded: r.Succeeded, Failed: r.Failed,
			UpdatedAt: now,
		}); err != nil {
			log.Printf("daily stats upsert %s failed: %v", r.Day, err)
		}
	}
}

// Daily 每日报表：先重算一遍让当天保持实时（0 点那次只是留档兜底），
// 返回最近 90 天，新日期在前。
func (s *DashboardSvc) Daily() ([]dto.DailyStatView, error) {
	refreshDailyStats(s.DB)
	rows, err := s.DB.Q.ListDailyStats(context.Background(), 90)
	if err != nil {
		return nil, err
	}
	out := make([]dto.DailyStatView, 0, len(rows))
	for _, r := range rows {
		out = append(out, dto.DailyStatView{
			Day: r.Day, Calls: r.Calls, Succeeded: r.Succeeded, Failed: r.Failed,
		})
	}
	return out, nil
}
