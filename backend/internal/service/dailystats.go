package service

import (
	"context"
	"log"
	"time"

	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// RunDailyStatsRollup 每日调用汇总兜底：计数本身由请求终态实时累加
// （CountRequestResult），这里只做回填——把 request_logs 里尚有日志但
// daily_stats 还没有行的天数补进去（INSERT OR IGNORE，不覆盖实时计数）。
// 原始日志按 LOG_RETENTION_DAYS 定期清理，汇总表永久留档；
// 统计口径与仪表盘「今日」一致，都是 UTC 整天。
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

// CountRequestResult 请求终态计数：调用方在每个请求结束时按发起日累加。
// day 用请求开始时刻的 UTC 日期，与该条 request_log 的 created_at 同口径。
func CountRequestResult(q *store.Queries, day string, succeeded bool) {
	ctx := context.Background()
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	if err := q.EnsureDailyStat(ctx, store.EnsureDailyStatParams{Day: day, UpdatedAt: now}); err != nil {
		log.Printf("daily stats ensure %s failed: %v", day, err)
		return
	}
	var ok, bad int64
	if succeeded {
		ok = 1
	} else {
		bad = 1
	}
	if err := q.IncrDailyStat(ctx, store.IncrDailyStatParams{
		Day: day, Calls: 1, Succeeded: ok, Failed: bad, UpdatedAt: now,
	}); err != nil {
		log.Printf("daily stats incr %s failed: %v", day, err)
	}
}

// refreshDailyStats 只回填缺行：INSERT OR IGNORE 保证已按请求实时计数的
// 天数不被日志重算结果覆盖（日志可能已被清理或中途丢行）。
func refreshDailyStats(db *platform.DB) {
	ctx := context.Background()
	rows, err := db.Q.AggregateDailyStats(ctx)
	if err != nil {
		log.Printf("daily stats aggregate failed: %v", err)
		return
	}
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	for _, r := range rows {
		if err := db.Q.BackfillDailyStat(ctx, store.BackfillDailyStatParams{
			Day: r.Day, Calls: r.Calls, Succeeded: r.Succeeded, Failed: r.Failed,
			UpdatedAt: now,
		}); err != nil {
			log.Printf("daily stats backfill %s failed: %v", r.Day, err)
		}
	}
}

// Daily 每日报表：先回填一遍缺失天，返回最近 90 天，新日期在前。
// 当天数据由请求计数实时累加，无需等 0 点。
// 报表要连续：库里没有行的日期也补一行 0，不能因为当天没请求就缺行。
func (s *DashboardSvc) Daily() ([]dto.DailyStatView, error) {
	refreshDailyStats(s.DB)
	rows, err := s.DB.Q.ListDailyStats(context.Background(), dailyStatDays)
	if err != nil {
		return nil, err
	}
	byDay := make(map[string]dto.DailyStatView, len(rows))
	for _, r := range rows {
		byDay[r.Day] = dto.DailyStatView{
			Day: r.Day, Calls: r.Calls, Succeeded: r.Succeeded, Failed: r.Failed,
		}
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	out := make([]dto.DailyStatView, 0, dailyStatDays)
	for i := 0; i < dailyStatDays; i++ {
		day := today.AddDate(0, 0, -i).Format("2006-01-02")
		if v, ok := byDay[day]; ok {
			out = append(out, v)
		} else {
			out = append(out, dto.DailyStatView{Day: day})
		}
	}
	return out, nil
}

const dailyStatDays = 90
