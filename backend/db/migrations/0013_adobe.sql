-- Adobe Firefly 渠道:cookie 号池 + sherlock ARP 会话(每号一条 VM)。
-- 模型公开名 gpt-image-2-adobe / gpt-image-2.5-flare,upstream_model 是 Adobe
-- modelVersion,档位 1K/2K/4K,参考图上限 6。enabled=0 待管理员上架。
INSERT OR IGNORE INTO models (public_name, upstream_model, provider, spec, prices, enabled) VALUES
('gpt-image-2-adobe',   'gpt-image-2',         'adobe', '{"id":"gpt-image-2-adobe","kind":"image","qualities":["1K","2K","4K"],"refImages":6,"refVideos":0,"refAudios":0}', '{}', 0),
('gpt-image-2.5-flare', 'gpt-image-2.5-flare', 'adobe', '{"id":"gpt-image-2.5-flare","kind":"image","qualities":["1K","2K","4K"],"refImages":6,"refVideos":0,"refAudios":0}', '{}', 0);
