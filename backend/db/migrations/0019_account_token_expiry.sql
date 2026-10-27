-- OpenAI 登录型凭据：记录 accessToken 到期时间（Unix 秒），支持提前刷新
ALTER TABLE provider_accounts ADD COLUMN token_expires_at INTEGER;
