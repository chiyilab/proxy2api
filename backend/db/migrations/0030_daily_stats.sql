-- 每日调用汇总：request_logs 按 LOG_RETENTION_DAYS 定期清理，
-- 每天 UTC 0 点把全天日志聚合到这里长期留档，供仪表盘每日报表。
CREATE TABLE IF NOT EXISTS daily_stats (
    day        TEXT PRIMARY KEY,
    calls      INTEGER NOT NULL DEFAULT 0,
    succeeded  INTEGER NOT NULL DEFAULT 0,
    failed     INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL DEFAULT ''
);
