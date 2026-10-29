package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"os"
	"strings"

	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// AES-256-GCM：key = sha256(DATA_SECRET)。渠道 API Key / 账号凭据密文落库，
// 格式 base64(nonce | ciphertext)。
func keyOf(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// ResolveDataSecret 解析落库数据加密密钥：DATA_SECRET 环境变量 >
// 显式配置的 JWT_SECRET > settings.data_secret 持久化随机密钥。
// 不能直接用 cfg.JWTSecret：未配置时它是临时随机的，重启后密文全变砖。
func ResolveDataSecret(q *store.Queries, cfg *config.Config) string {
	if s := strings.TrimSpace(os.Getenv("DATA_SECRET")); s != "" {
		return s
	}
	if strings.TrimSpace(os.Getenv("JWT_SECRET")) != "" {
		return cfg.JWTSecret
	}
	const key = "data_secret"
	if row, err := q.GetSetting(context.Background(), key); err == nil && strings.TrimSpace(row.Value) != "" {
		return row.Value
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	v := hex.EncodeToString(b)
	if err := q.UpsertSetting(context.Background(), store.UpsertSettingParams{Key: key, Value: v}); err != nil {
		log.Printf("config: persist data secret failed, falling back to ephemeral: %v", err)
	} else {
		log.Println("config: DATA_SECRET/JWT_SECRET not set, generated and persisted data secret (settings.data_secret)")
	}
	return v
}

func EncryptKey(secret, plaintext string) (string, error) {
	block, err := aes.NewCipher(keyOf(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plaintext), nil)), nil
}

func DecryptKey(secret, ciphertext string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(keyOf(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
