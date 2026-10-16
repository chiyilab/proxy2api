-- 模型表独立出来：号池模型 = 内置目录 + 售价配置，不再绑上游渠道。
-- 默认种子两枚（gpt-image-2 / gpt-text，参考图各 6），enabled=0 待管理员配价上架。
CREATE TABLE models (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    public_name    TEXT    NOT NULL UNIQUE,
    upstream_model TEXT    NOT NULL,
    spec           TEXT    NOT NULL DEFAULT '{}',
    prices         TEXT    NOT NULL DEFAULT '{}',
    price_in       REAL    NOT NULL DEFAULT 0,
    enabled        INTEGER NOT NULL DEFAULT 0,
    created_at     TEXT    NOT NULL DEFAULT (datetime('now'))
);
INSERT INTO models (public_name, upstream_model, spec, prices, enabled) VALUES
('gpt-image-2', 'gpt-image-2', '{"id":"gpt-image-2","kind":"image","qualities":["1K"],"refImages":6,"refVideos":0,"refAudios":0}', '{}', 0),
('gpt-text',    'gpt-text',    '{"id":"gpt-text","kind":"text","qualities":["按次"],"refImages":6,"refVideos":0,"refAudios":0}', '{}', 0);
