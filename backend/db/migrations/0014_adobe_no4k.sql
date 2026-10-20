-- adobe 模型档位收敛到 1K/2K:已有库的 spec 里还留着 4K,直接整段重写。
UPDATE models SET spec = '{"id":"gpt-image-2-adobe","kind":"image","qualities":["1K","2K"],"refImages":6,"refVideos":0,"refAudios":0}' WHERE public_name = 'gpt-image-2-adobe' AND provider = 'adobe';
UPDATE models SET spec = '{"id":"gpt-image-2.5-flare","kind":"image","qualities":["1K","2K"],"refImages":6,"refVideos":0,"refAudios":0}' WHERE public_name = 'gpt-image-2.5-flare' AND provider = 'adobe';
