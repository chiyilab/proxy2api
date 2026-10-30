-- gpt-image-2.5 拆分为 flare / sunburst 两个公开型号：
-- 上游仍走 ChatGPT Web auto 路由（与 gpt-image-2.5 相同路径），
-- 规格沿用 1K/2K/4K + 参考图 16。
INSERT OR IGNORE INTO models (public_name, upstream_model, provider, spec, prices, enabled) VALUES
('gpt-image-2.5-flare',    'gpt-image-2.5-flare',    'openai', '{"id":"gpt-image-2.5-flare","kind":"image","qualities":["1K","2K","4K"],"refImages":16,"refVideos":0,"refAudios":0}',    '{}', 0),
('gpt-image-2.5-sunburst', 'gpt-image-2.5-sunburst', 'openai', '{"id":"gpt-image-2.5-sunburst","kind":"image","qualities":["1K","2K","4K"],"refImages":16,"refVideos":0,"refAudios":0}', '{}', 0);

-- 旧型号下架：软删保留历史计数，重导/恢复不丢数据。
UPDATE models
SET enabled = 0, deleted = 1
WHERE public_name = 'gpt-image-2.5';
