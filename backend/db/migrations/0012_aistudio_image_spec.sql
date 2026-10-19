-- 两个 aistudio 生图模型升规格:参考图上限 6,输出档位 1K/2K/4K。
UPDATE models SET spec = '{"id":"nano-banana-2","kind":"image","qualities":["1K","2K","4K"],"refImages":6,"refVideos":0,"refAudios":0}'
WHERE public_name = 'nano-banana-2' AND provider = 'aistudio';
UPDATE models SET spec = '{"id":"nano-banana-pro","kind":"image","qualities":["1K","2K","4K"],"refImages":6,"refVideos":0,"refAudios":0}'
WHERE public_name = 'nano-banana-pro' AND provider = 'aistudio';
