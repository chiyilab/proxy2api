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

	// 上游出口代理：chatgpt 直连常被墙/风控，账号级统一出口。
	// 支持 http(s)://user:pass@host:port / socks5://host:port；空 = 直连。
	UpstreamProxy string

	// S3 兼容对象存储（自建 RustFS / RainS3 / 腾讯 COS 均可）。
	// S3_ENDPOINT 为空 = 未配置存储，所有存储操作报"不可用"，进程照常启动。
	S3Endpoint      string
	S3Region        string
	S3AccessKey     string
	S3SecretKey     string
	S3PublicBucket  string // 公开桶：匿名可读直链（logo 等）
	S3PrivateBucket string // 私有桶：一切访问走预签名
	S3PublicURL     string // 公开桶直链基底（如 R2 的 pub-*.r2.dev / 自定义域）；空则按 endpoint 推导
	RetentionDays   int    // 私有桶对象 TTL 天数；≤0 不过期
	LogRetentionDays int   // request_logs 保留天数；≤0 不清理
}

func (c *Config) New() {
	c.Port = strings.TrimSpace(os.Getenv("PORT"))
	if c.Port == "" {
		c.Port = "8080"
	}
	c.SQLitePath = strings.TrimSpace(os.Getenv("SQLITE_PATH"))
	if c.SQLitePath == "" {
		c.SQLitePath = "vivid2api.db"
	}

	c.S3Endpoint = strings.TrimRight(strings.TrimSpace(os.Getenv("S3_ENDPOINT")), "/")
	c.S3Region = strings.TrimSpace(os.Getenv("S3_REGION"))
	if c.S3Region == "" {
		c.S3Region = "auto"
	}
	c.S3AccessKey = strings.TrimSpace(os.Getenv("S3_ACCESS_KEY"))
	c.S3SecretKey = strings.TrimSpace(os.Getenv("S3_SECRET_KEY"))
	c.S3PublicBucket = strings.TrimSpace(os.Getenv("S3_PUBLIC_BUCKET"))
	if c.S3PublicBucket == "" {
		c.S3PublicBucket = "vivid2api-public"
	}
	c.S3PrivateBucket = strings.TrimSpace(os.Getenv("S3_PRIVATE_BUCKET"))
	if c.S3PrivateBucket == "" {
		c.S3PrivateBucket = "vivid2api-private"
	}
	c.JWTSecret = strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if c.JWTSecret == "" {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		c.JWTSecret = hex.EncodeToString(b)
		log.Println("config: JWT_SECRET not set, generated ephemeral secret (sessions reset on restart)")
	}
	c.S3PublicURL = strings.TrimSpace(os.Getenv("S3_PUBLIC_URL"))
	c.UpstreamProxy = strings.TrimSpace(os.Getenv("UPSTREAM_PROXY"))
	if days, err := strconv.Atoi(strings.TrimSpace(os.Getenv("RETENTION_DAYS"))); err == nil {
		c.RetentionDays = days
	}
	c.LogRetentionDays = 3
	if days, err := strconv.Atoi(strings.TrimSpace(os.Getenv("LOG_RETENTION_DAYS"))); err == nil {
		c.LogRetentionDays = days
	}
}
