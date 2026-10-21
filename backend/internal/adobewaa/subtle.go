package adobewaa

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash"
	"strings"
)

// subtleReq 是 shim 侧 crypto.subtle 到宿主的线格式；所有二进制字段为 base64
type subtleReq struct {
	Op        string `json:"op"`
	Name      string `json:"name"`
	Hash      string `json:"hash"`
	Key       string `json:"key"`
	Data      string `json:"data"`
	IV        string `json:"iv"`
	Counter   string `json:"counter"`
	AAD       string `json:"aad"`
	Label     string `json:"label"`
	TagLength int    `json:"tagLength"`
}

func subtleHash(name string) (func() hash.Hash, crypto.Hash, error) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "SHA-1":
		return sha1.New, crypto.SHA1, nil
	case "SHA-256", "":
		return sha256.New, crypto.SHA256, nil
	case "SHA-384":
		return sha512.New384, crypto.SHA384, nil
	case "SHA-512":
		return sha512.New, crypto.SHA512, nil
	}
	return nil, 0, fmt.Errorf("unsupported hash %q", name)
}

func b64(s string) []byte {
	b, _ := base64.StdEncoding.DecodeString(s)
	return b
}

// subtleOp 以原生实现 WebCrypto 的 digest / encrypt / decrypt / sign
func subtleOp(raw string) (string, error) {
	var r subtleReq
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return "", err
	}
	data := b64(r.Data)
	hf, ch, herr := subtleHash(r.Hash)
	name := strings.ToUpper(r.Name)

	var out []byte
	switch r.Op {
	case "digest":
		if herr != nil {
			return "", herr
		}
		h := hf()
		h.Write(data)
		out = h.Sum(nil)
	case "sign":
		if herr != nil {
			return "", herr
		}
		m := hmac.New(hf, b64(r.Key))
		m.Write(data)
		out = m.Sum(nil)
	case "encrypt", "decrypt":
		enc := r.Op == "encrypt"
		switch name {
		case "RSA-OAEP":
			if herr != nil {
				return "", herr
			}
			if !enc {
				return "", fmt.Errorf("RSA-OAEP decrypt unsupported")
			}
			pub, err := x509.ParsePKIXPublicKey(b64(r.Key))
			if err != nil {
				return "", err
			}
			rk, ok := pub.(*rsa.PublicKey)
			if !ok {
				return "", fmt.Errorf("not an RSA key")
			}
			_ = ch
			o, err := rsa.EncryptOAEP(hf(), rand.Reader, rk, data, b64(r.Label))
			if err != nil {
				return "", err
			}
			out = o
		case "AES-GCM", "AES-CTR", "AES-CBC":
			blk, err := aes.NewCipher(b64(r.Key))
			if err != nil {
				return "", err
			}
			switch name {
			case "AES-GCM":
				tl := r.TagLength
				if tl == 0 {
					tl = 128
				}
				g, err := cipher.NewGCMWithTagSize(blk, tl/8)
				if err != nil {
					// 非标准 IV 长度
					g, err = cipher.NewGCMWithNonceSize(blk, len(b64(r.IV)))
					if err != nil {
						return "", err
					}
				}
				iv := b64(r.IV)
				if len(iv) != g.NonceSize() {
					g, err = cipher.NewGCMWithNonceSize(blk, len(iv))
					if err != nil {
						return "", err
					}
				}
				if enc {
					out = g.Seal(nil, iv, data, b64(r.AAD))
				} else {
					o, err := g.Open(nil, iv, data, b64(r.AAD))
					if err != nil {
						return "", err
					}
					out = o
				}
			case "AES-CTR":
				ctr := b64(r.Counter)
				if len(ctr) != aes.BlockSize {
					return "", fmt.Errorf("bad counter length")
				}
				out = make([]byte, len(data))
				cipher.NewCTR(blk, ctr).XORKeyStream(out, data)
			case "AES-CBC":
				iv := b64(r.IV)
				if len(iv) != aes.BlockSize {
					return "", fmt.Errorf("bad iv length")
				}
				if enc {
					pad := aes.BlockSize - len(data)%aes.BlockSize
					buf := append(append([]byte{}, data...), make([]byte, pad)...)
					for i := len(data); i < len(buf); i++ {
						buf[i] = byte(pad)
					}
					out = make([]byte, len(buf))
					cipher.NewCBCEncrypter(blk, iv).CryptBlocks(out, buf)
				} else {
					if len(data) == 0 || len(data)%aes.BlockSize != 0 {
						return "", fmt.Errorf("bad ciphertext length")
					}
					buf := make([]byte, len(data))
					cipher.NewCBCDecrypter(blk, iv).CryptBlocks(buf, data)
					pad := int(buf[len(buf)-1])
					if pad == 0 || pad > aes.BlockSize || pad > len(buf) {
						return "", fmt.Errorf("bad padding")
					}
					out = buf[:len(buf)-pad]
				}
			}
		default:
			return "", fmt.Errorf("unsupported algorithm %q", r.Name)
		}
	default:
		return "", fmt.Errorf("unsupported op %q", r.Op)
	}
	return base64.StdEncoding.EncodeToString(out), nil
}
