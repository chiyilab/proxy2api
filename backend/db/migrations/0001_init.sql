-- proxy2api 初始 schema(SQLite)

-- 用户
CREATE TABLE users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    username      TEXT    NOT NULL UNIQUE,
    email         TEXT    NOT NULL UNIQUE,
    password_hash TEXT    NOT NULL,
    role          TEXT    NOT NULL DEFAULT 'user',
    balance       REAL    NOT NULL DEFAULT 0,
    status        TEXT    NOT NULL DEFAULT 'active',
    created_at    TEXT    NOT NULL DEFAULT (datetime('now')),
    updated_at    TEXT    NOT NULL DEFAULT (datetime('now'))
);

-- 上游渠道：可对外提供 OpenAI 兼容调用的账号/端点
CREATE TABLE channels (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL UNIQUE,
    type        TEXT    NOT NULL DEFAULT 'openai',
    base_url    TEXT    NOT NULL,
    api_key     TEXT    NOT NULL,
    priority    INTEGER NOT NULL DEFAULT 10,
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  TEXT    NOT NULL DEFAULT (datetime('now')),
    updated_at  TEXT    NOT NULL DEFAULT (datetime('now'))
);

-- 对外下发的令牌(API Key)
CREATE TABLE tokens (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id      INTEGER NOT NULL REFERENCES users(id),
    name         TEXT    NOT NULL,
    key_hash     TEXT    NOT NULL UNIQUE,
    key_prefix   TEXT    NOT NULL,
    quota_total  REAL    NOT NULL DEFAULT 0,
    quota_used   REAL    NOT NULL DEFAULT 0,
    expire_at    TEXT,
    enabled      INTEGER NOT NULL DEFAULT 1,
    created_at   TEXT    NOT NULL DEFAULT (datetime('now'))
);

-- 对外模型名 → 上游模型/渠道的映射与定价
CREATE TABLE model_mappings (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    public_name    TEXT    NOT NULL,
    upstream_model TEXT    NOT NULL,
    channel_id     INTEGER NOT NULL REFERENCES channels(id),
    price_in       REAL    NOT NULL DEFAULT 0,
    price_out      REAL    NOT NULL DEFAULT 0,
    enabled        INTEGER NOT NULL DEFAULT 1,
    UNIQUE (public_name, channel_id)
);

-- 调用日志
CREATE TABLE request_logs (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    token_id          INTEGER REFERENCES tokens(id),
    channel_id        INTEGER REFERENCES channels(id),
    model             TEXT    NOT NULL,
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    cost              REAL    NOT NULL DEFAULT 0,
    duration_ms       INTEGER NOT NULL DEFAULT 0,
    status            TEXT    NOT NULL,
    client_ip         TEXT,
    created_at        TEXT    NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_request_logs_created_at ON request_logs(created_at);
CREATE INDEX idx_request_logs_token_id ON request_logs(token_id);

-- 键值系统设置
CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value      TEXT    NOT NULL DEFAULT '',
    updated_at TEXT    NOT NULL DEFAULT (datetime('now'))
);
