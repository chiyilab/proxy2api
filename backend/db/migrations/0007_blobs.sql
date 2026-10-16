-- 无对象存储时的本地兜底：参考素材与产物直接存 SQLite。
CREATE TABLE blobs (
    key        TEXT PRIMARY KEY,
    mime       TEXT NOT NULL DEFAULT '',
    data       BLOB NOT NULL,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
