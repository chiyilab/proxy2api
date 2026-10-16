-- 调用日志补失败原因：管理员能直接看到上游拒绝/账号处置理由。
ALTER TABLE request_logs ADD COLUMN error TEXT NOT NULL DEFAULT '';
