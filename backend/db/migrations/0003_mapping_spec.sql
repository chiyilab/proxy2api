-- 模型映射扩展：spec=导入时上游 /v1/models 规格快照（JSON），
-- prices=分档售价 JSON {"1K":80,...}；同渠道同上游模型唯一，供幂等重导。
ALTER TABLE model_mappings ADD COLUMN spec    TEXT NOT NULL DEFAULT '';
ALTER TABLE model_mappings ADD COLUMN prices  TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_mapping_ch_up ON model_mappings(channel_id, upstream_model);
