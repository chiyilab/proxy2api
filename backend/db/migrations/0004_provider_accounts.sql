-- 凭据型账号池（老 vivid provider_accounts 语义）：
-- provider=openai/gojelly/listenhub/trae，credential=AES-GCM 密文，
-- credential_hash=sha256(明文) 用于幂等去重；status: importing/normal/failed/limited。
CREATE TABLE provider_accounts (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    provider        TEXT    NOT NULL,
    name            TEXT    NOT NULL,
    credential      TEXT    NOT NULL DEFAULT '',
    credential_hash TEXT    NOT NULL DEFAULT '',
    weight          INTEGER NOT NULL DEFAULT 1,
    concurrency     INTEGER NOT NULL DEFAULT 1,
    status          TEXT    NOT NULL DEFAULT 'importing',
    note            TEXT    NOT NULL DEFAULT '',
    active          INTEGER NOT NULL DEFAULT 1,
    running_count   INTEGER NOT NULL DEFAULT 0,
    success_count   INTEGER NOT NULL DEFAULT 0,
    failed_count    INTEGER NOT NULL DEFAULT 0,
    points_remaining REAL,                          -- gojelly/listenhub/trae 额度
    quota_remaining INTEGER,                        -- openai 日配额
    quota_reset_at  INTEGER,                        -- unix 秒
    created_at      TEXT    NOT NULL DEFAULT (datetime('now')),
    last_used_at    TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_pacc_hash ON provider_accounts(provider, credential_hash);
CREATE INDEX IF NOT EXISTS idx_pacc_provider ON provider_accounts(provider);
