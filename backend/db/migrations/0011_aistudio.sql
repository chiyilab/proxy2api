-- models 增加 provider:openai(chatgpt 网关)/aistudio(Google AI Studio 纯协议 WAA)。
-- 种子三枚 aistudio 模型:nano-banana-2 / nano-banana-pro 出图,gemini-3.8-flash 文字。
ALTER TABLE models ADD COLUMN provider TEXT NOT NULL DEFAULT 'openai';
INSERT OR IGNORE INTO models (public_name, upstream_model, provider, spec, prices, enabled) VALUES
('gemini-3.8-flash', 'gemini-3.8-flash',   'aistudio', '{"id":"gemini-3.8-flash","kind":"text","qualities":["按次"],"refImages":0,"refVideos":0,"refAudios":0}', '{}', 0),
('nano-banana-2',    'gemini-nano-banana-2.1', 'aistudio', '{"id":"nano-banana-2","kind":"image","qualities":["1K","2K","4K"],"refImages":6,"refVideos":0,"refAudios":0}', '{}', 0),
('nano-banana-pro',  'gemini-3-pro-image', 'aistudio', '{"id":"nano-banana-pro","kind":"image","qualities":["1K","2K","4K"],"refImages":6,"refVideos":0,"refAudios":0}', '{}', 0);
