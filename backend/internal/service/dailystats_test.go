package service

import (
	"context"
	"testing"
	"time"
)

// 每日报表必须连续：没有请求的日期也要有一行 0，且真实计数正确合并。
func TestDailyFillsMissingDays(t *testing.T) {
	db := newTestDB(t)
	svc := &DashboardSvc{DB: db}

	rows, err := svc.Daily()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != dailyStatDays {
		t.Fatalf("rows = %d, want %d", len(rows), dailyStatDays)
	}
	today := time.Now().UTC().Format("2006-01-02")
	if rows[0].Day != today {
		t.Fatalf("first day = %s, want %s", rows[0].Day, today)
	}
	for _, r := range rows {
		if r.Calls != 0 || r.Succeeded != 0 || r.Failed != 0 {
			t.Fatalf("empty report has non-zero row: %+v", r)
		}
	}

	ctx := context.Background()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO request_logs (model, status) VALUES (?, ?)`, "gpt-image-2", "succeeded"); err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := time.Now().UTC().AddDate(0, 0, -2).Format("2006-01-02") + " 12:00:00"
	if _, err := db.ExecContext(ctx,
		`INSERT INTO request_logs (model, status, created_at) VALUES (?, ?, ?)`,
		"gpt-image-2", "failed", twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	rows, err = svc.Daily()
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Calls != 1 || rows[0].Succeeded != 1 {
		t.Fatalf("today = %+v, want calls 1 succeeded 1", rows[0])
	}
	if rows[1].Calls != 0 {
		t.Fatalf("yesterday = %+v, want zero row", rows[1])
	}
	if rows[2].Calls != 1 || rows[2].Failed != 1 {
		t.Fatalf("two days ago = %+v, want calls 1 failed 1", rows[2])
	}
}
