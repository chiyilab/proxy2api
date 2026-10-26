-- Flow（Google Veo）视频模型：对外只暴露两个名字，内部按 时长/方向/参考图 映射。
INSERT OR IGNORE INTO models (public_name, upstream_model, spec, prices, enabled) VALUES
('veo-3.1-fast', 'veo-3.1-fast',
 '{"id":"veo-3.1-fast","kind":"video","qualities":["8s"],"refImages":3,"refVideos":0,"refAudios":0}',
 '{}', 0),
('veo-omni-flash', 'veo-omni-flash',
 '{"id":"veo-omni-flash","kind":"video","qualities":["8s","10s"],"refImages":3,"refVideos":0,"refAudios":0}',
 '{}', 0);
