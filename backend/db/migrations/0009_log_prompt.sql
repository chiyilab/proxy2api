-- 调用日志补提示词：排障时能直接看到这次转发生成的是什么。
ALTER TABLE request_logs ADD COLUMN prompt TEXT NOT NULL DEFAULT '';
