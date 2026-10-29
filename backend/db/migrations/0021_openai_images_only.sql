-- 产品收敛：号池只保留 ChatGPT 出图/改图。
-- 移除 Google（AI Studio / Flow）账号与模型，以及视频、Gemini 文字、转写模型。
-- 历史迁移文件（0011/0012/0017/0018/0020）保留用于已部署库的版本连续性，
-- 本迁移统一做一次数据清理，新库执行完也是纯 OpenAI 图片模型。
DELETE FROM provider_accounts WHERE provider <> 'openai';

DELETE FROM models
WHERE provider <> 'openai'
   OR public_name IN ('nano-banana-2', 'nano-banana-pro', 'veo-3.1-fast', 'veo-omni-flash', 'gemini-3.8-flash', 'gpt-text');

DELETE FROM settings WHERE key LIKE 'flow_%';

-- 上游实际 1K 出图；2K/4K 由服务端内置 CatmullRom 重采样放大。
-- 参考图按 OpenAI gpt-image 上限 16 张。
UPDATE models
SET spec = '{"id":"gpt-image-2","kind":"image","qualities":["1K","2K","4K"],"refImages":16,"refVideos":0,"refAudios":0}'
WHERE public_name = 'gpt-image-2';
