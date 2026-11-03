-- name: InsertRequestLog :one
INSERT INTO request_logs
    (token_id, channel_id, account_id, upstream_url, model, prompt, params, prompt_tokens, completion_tokens, cost, duration_ms, status, client_ip, error)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: UpdateRequestLog :exec
UPDATE request_logs SET status = ?, duration_ms = ?, error = ?, account_id = ? WHERE id = ?;

-- name: SetRequestLogAccount :exec
UPDATE request_logs SET account_id = ? WHERE id = ?;

-- name: ListRequestLogs :many
SELECT * FROM request_logs
ORDER BY id DESC
LIMIT ? OFFSET ?;

-- name: CountRequestLogs :one
SELECT COUNT(*) FROM request_logs;

-- name: FailRunningRequestLogs :exec
UPDATE request_logs SET status = 'failed', error = ? WHERE status = 'running';

-- name: DeleteLogsBefore :exec
DELETE FROM request_logs WHERE created_at < ?;

-- name: RequestLogStats :one
SELECT count(*) AS calls,
       COALESCE(sum(cost), 0) AS cost,
       COALESCE(sum(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0) AS failed
FROM request_logs
WHERE created_at >= ?;

-- name: AggregateDailyStats :many
SELECT substr(created_at, 1, 10) AS day,
       COUNT(*) AS calls,
       CAST(SUM(CASE WHEN status = 'succeeded' THEN 1 ELSE 0 END) AS INTEGER) AS succeeded,
       CAST(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END) AS INTEGER) AS failed
FROM request_logs
GROUP BY day;

-- name: EnsureDailyStat :exec
INSERT OR IGNORE INTO daily_stats (day, calls, succeeded, failed, updated_at)
VALUES (?, 0, 0, 0, ?);

-- name: IncrDailyStat :exec
UPDATE daily_stats SET calls = calls + ?, succeeded = succeeded + ?, failed = failed + ?, updated_at = ? WHERE day = ?;

-- name: BackfillDailyStat :exec
INSERT OR IGNORE INTO daily_stats (day, calls, succeeded, failed, updated_at)
VALUES (?, ?, ?, ?, ?);

-- name: ListDailyStats :many
SELECT day, calls, succeeded, failed, updated_at FROM daily_stats
ORDER BY day DESC
LIMIT ?;
