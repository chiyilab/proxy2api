-- 图片结果直接以 base64 落库；不再提供产物 URL / 图片转发接口。
-- 0022 的 image_tasks 是上一版转发方案的临时表，这里一并清掉。
CREATE TABLE IF NOT EXISTS image_results (
    id         TEXT PRIMARY KEY,
    b64        TEXT NOT NULL,
    mime       TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_image_results_created ON image_results(created_at);
DROP TABLE IF EXISTS image_tasks;
