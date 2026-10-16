-- 调用日志挂到账号池转发：记账号 + 实际调用的上游地址。
ALTER TABLE request_logs ADD COLUMN account_id INTEGER;
ALTER TABLE request_logs ADD COLUMN upstream_url TEXT NOT NULL DEFAULT '';
