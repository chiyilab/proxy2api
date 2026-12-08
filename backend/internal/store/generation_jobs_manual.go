package store

// vivid 协议 generation_jobs 手写存取层：表小且访问面窄，
// 与 sqlc 生成代码同风格（DBTX/Queries），不引入 lease 续约——
// 单进程 SQLite 部署，执行 goroutine 与进程同生共死。

import (
	"context"
	"database/sql"
	"time"
)

type GenerationJob struct {
	ID         string
	TokenID    int64
	Model      string
	Status     string
	ResultText *string
	BlobKey    *string
	Error      string
	CreatedAt  int64
	ExpiresAt  *int64
}

const generationJobColumns = "id, token_id, model, status, result_text, blob_key, error, created_at, expires_at"

func scanGenerationJob(row interface{ Scan(...interface{}) error }) (GenerationJob, error) {
	var j GenerationJob
	err := row.Scan(&j.ID, &j.TokenID, &j.Model, &j.Status, &j.ResultText, &j.BlobKey, &j.Error, &j.CreatedAt, &j.ExpiresAt)
	return j, err
}

func (q *Queries) CreateGenerationJob(ctx context.Context, id string, tokenID int64, model string, createdAtMs int64) error {
	_, err := q.db.ExecContext(ctx,
		"INSERT INTO generation_jobs (id, token_id, model, status, created_at) VALUES (?, ?, ?, 'running', ?)",
		id, tokenID, model, createdAtMs)
	return err
}

// GetGenerationJob 读单任务；带 token 作用域防跨令牌探测，过期回放直接 ErrNoRows。
func (q *Queries) GetGenerationJob(ctx context.Context, id string, tokenID int64) (GenerationJob, error) {
	row := q.db.QueryRowContext(ctx,
		"SELECT "+generationJobColumns+" FROM generation_jobs WHERE id = ? AND token_id = ? AND (expires_at IS NULL OR expires_at > ?)",
		id, tokenID, time.Now().UnixMilli())
	return scanGenerationJob(row)
}

// CompleteGenerationJob 终态落库；仅 running 可完成（防重复完成覆盖）。
func (q *Queries) CompleteGenerationJob(ctx context.Context, id, status string, resultText, blobKey *string, failure string, replayTTL time.Duration) error {
	expires := time.Now().Add(replayTTL).UnixMilli()
	res, err := q.db.ExecContext(ctx,
		"UPDATE generation_jobs SET status = ?, result_text = ?, blob_key = ?, error = ?, expires_at = ? WHERE id = ? AND status = 'running'",
		status, resultText, blobKey, failure, expires, id)
	if err == nil {
		if n, nerr := res.RowsAffected(); nerr == nil && n == 0 {
			return sql.ErrNoRows
		}
	}
	return err
}

// SweepGenerationJobs 启动清扫：进程重启后残留 running 必然是死任务，判失败。
// 返回清扫行数。
func (q *Queries) SweepGenerationJobs(ctx context.Context, replayTTL time.Duration) (int64, error) {
	expires := time.Now().Add(replayTTL).UnixMilli()
	res, err := q.db.ExecContext(ctx,
		"UPDATE generation_jobs SET status = 'failed', error = 'Generation interrupted; please submit a new request', expires_at = ? WHERE status = 'running'",
		expires)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteGenerationJobsBefore 清理过期回放（毫秒时间戳）。
func (q *Queries) DeleteGenerationJobsBefore(ctx context.Context, beforeMs int64) error {
	_, err := q.db.ExecContext(ctx,
		"DELETE FROM generation_jobs WHERE expires_at IS NOT NULL AND expires_at < ?", beforeMs)
	return err
}
