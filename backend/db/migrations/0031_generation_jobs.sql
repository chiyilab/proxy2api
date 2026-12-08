-- vivid 协议持久化生成任务：NDJSON 首帧携 jobId，断流可凭 jobId 续等。
-- 单进程部署：执行 goroutine 与库同生共死，崩溃残留 running 由启动清扫判失败，
-- 不引入 vivid2api 那套 lease 续约机制。
CREATE TABLE generation_jobs (
    id          TEXT PRIMARY KEY,
    token_id    INTEGER NOT NULL,
    model       TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL CHECK (status IN ('running', 'succeeded', 'failed')),
    result_text TEXT,
    blob_key    TEXT,
    error       TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER
);
CREATE INDEX idx_generation_jobs_token ON generation_jobs(token_id, created_at);
