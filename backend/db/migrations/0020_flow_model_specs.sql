-- Flow 视频模型规格对齐 vivid 协议：
--   qualities = 清晰度档位（720p），duration 只允许 options / range；
--   固定时长也用 options + 单值表达（fixed 已废弃）。
--   之前把时长写进了 qualities，导致 /v1/models 里既没有分辨率也没有 duration。
UPDATE models
SET spec = '{"id":"veo-3.1-fast","kind":"video","qualities":["720p"],"duration":{"mode":"options","options":[8]},"refImages":3,"refVideos":0,"refAudios":0}'
WHERE public_name = 'veo-3.1-fast';

UPDATE models
SET spec = '{"id":"veo-omni-flash","kind":"video","qualities":["720p"],"duration":{"mode":"options","options":[8,10]},"refImages":3,"refVideos":0,"refAudios":0}'
WHERE public_name = 'veo-omni-flash';
