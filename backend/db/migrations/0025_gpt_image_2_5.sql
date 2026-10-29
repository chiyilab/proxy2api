-- 新增 gpt-image-2.5：上游走 ChatGPT Web auto 路由，参数与 gpt-image-2 一致。
INSERT OR IGNORE INTO models (public_name, upstream_model, provider, spec, prices, enabled) VALUES
('gpt-image-2.5', 'gpt-image-2.5', 'openai', '{"id":"gpt-image-2.5","kind":"image","qualities":["1K"],"refImages":6,"refVideos":0,"refAudios":0}', '{}', 0);
