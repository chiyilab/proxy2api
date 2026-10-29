-- gpt-image-2.5 与 gpt-image-2 对齐：上游 1K 出图，2K/4K 由服务端
-- CatmullRom 重采样放大；参考图按 OpenAI gpt-image 上限 16 张。
UPDATE models
SET spec = '{"id":"gpt-image-2.5","kind":"image","qualities":["1K","2K","4K"],"refImages":16,"refVideos":0,"refAudios":0}'
WHERE public_name = 'gpt-image-2.5';
