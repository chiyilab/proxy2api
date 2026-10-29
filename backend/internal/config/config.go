package config

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"strconv"
	"strings"
)

// Config 由 fun.Wired 装配,New() 为容器初始化钩子。
type Config struct {
	Port       string
	SQLitePath string
	JWTSecret  string // HS256 签名密钥；空 = 启动时随机生成（重启后旧会话全部失效）
	// DataSecret 落库数据加密密钥（账号凭据/渠道 key/HMAC 签名）。
	// 不能用 JWT_SECRET 兜底：它未配置时每次重启随机换，密文全部失效。
	// 解析优先级见 service.ResolveDataSecret（DATA_SECRET 环境变量 >
	// 固定的 JWT_SECRET > settings.data_secret 持久化随机密钥）。
	DataSecret string

	// 上游代理唯一来源为 settings.upstream_proxy（管理台设置页），不走环境变量。

	LogRetentionDays int // request_logs 保留天数；默认 1 天（24 小时），≤0 不清理
}

func (c *Config) New() {
	c.Port = strings.TrimSpace(os.Getenv("PORT"))
	if c.Port == "" {
		c.Port = "8080"
	}
	c.SQLitePath = strings.TrimSpace(os.Getenv("SQLITE_PATH"))
	if c.SQLitePath == "" {
		c.SQLitePath = "proxy2api.db"
	}

	c.JWTSecret = strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if c.JWTSecret == "" {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		c.JWTSecret = hex.EncodeToString(b)
		log.Println("config: JWT_SECRET not set, generated ephemeral secret (sessions reset on restart)")
	}
	c.LogRetentionDays = 1
	if days, err := strconv.Atoi(strings.TrimSpace(os.Getenv("LOG_RETENTION_DAYS"))); err == nil {
		c.LogRetentionDays = days
	}
}
