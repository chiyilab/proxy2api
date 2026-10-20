-- 模型删除改软删:deleted=1 隐藏,重导/恢复时历史计数不丢。
ALTER TABLE models ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0;
