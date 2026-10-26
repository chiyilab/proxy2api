package adobewaa

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"errors"
)

// AES-GCM 后端：FingerprintJS 的 ARP 代理响应是 AES-GCM 密文，goja 自带的
// SubtleCrypto 是桩（返回全零），真 agent 因此解不开、最终 Client timeout。
func aesGcmDecryptHex(keyHex, ivHex, dataHex string) (string, error) {
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return "", err
	}
	iv, err := hex.DecodeString(ivHex)
	if err != nil {
		return "", err
	}
	data, err := hex.DecodeString(dataHex)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(iv) != gcm.NonceSize() {
		return "", errors.New("aes-gcm: bad nonce size")
	}
	out, err := gcm.Open(nil, iv, data, nil)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(out), nil
}

func aesGcmEncryptHex(keyHex, ivHex, dataHex string) (string, error) {
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return "", err
	}
	iv, err := hex.DecodeString(ivHex)
	if err != nil {
		return "", err
	}
	data, err := hex.DecodeString(dataHex)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(iv) != gcm.NonceSize() {
		return "", errors.New("aes-gcm: bad nonce size")
	}
	return hex.EncodeToString(gcm.Seal(nil, iv, data, nil)), nil
}
