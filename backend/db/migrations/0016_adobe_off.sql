-- adobe 渠道下线(上游 3p 网关 408,免费号无合作模型入口):模型软删隐藏,
-- provider 代码与账号保留待上游恢复。
UPDATE models SET deleted = 1 WHERE provider = 'adobe';
