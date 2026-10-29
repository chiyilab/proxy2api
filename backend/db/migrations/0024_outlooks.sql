-- 注册机邮箱池：Outlook/Microsoft 凭据（email----password----client_id----refresh_token）。
-- status: verifying（导入待验证）/ active（可注册）/ registering（注册中）/
--         used（已产出账号）/ disabled（凭据失效）。
-- password / refresh_token 落库前用 DATA_SECRET AES-GCM 加密。
CREATE TABLE IF NOT EXISTS outlooks (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    email         TEXT    NOT NULL UNIQUE,
    password      TEXT    NOT NULL DEFAULT '',
    client_id     TEXT    NOT NULL DEFAULT '',
    refresh_token TEXT    NOT NULL DEFAULT '',
    status        TEXT    NOT NULL DEFAULT 'verifying',
    note          TEXT    NOT NULL DEFAULT '',
    last_error    TEXT    NOT NULL DEFAULT '',
    created_at    TEXT    NOT NULL DEFAULT (datetime('now')),
    updated_at    TEXT    NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_outlooks_status ON outlooks(status);
