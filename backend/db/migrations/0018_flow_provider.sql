-- veo 视频模型归属 Google 号池（与 aistudio 共用凭据）；
-- 0017 漏设 provider 落成 openai，调度/测试会把它们派给 chatgpt 账号。
UPDATE models SET provider = 'aistudio' WHERE public_name IN ('veo-3.1-fast', 'veo-omni-flash');
