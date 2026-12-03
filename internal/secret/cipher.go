// Package secret 提供敏感配置与第三方凭证的对称加解密能力。
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Cipher 定义敏感字段加解密契约，保障密钥落库前密文隔离，空串原样穿透。
type Cipher interface {
	// Encrypt 将明文加密为带随机初始向量的 Base64 密文串。
	Encrypt(plaintext string) (string, error)
	// Decrypt 验证并还原密文；若秘钥不匹配或数据被篡改则返回错误。
	Decrypt(ciphertext string) (string, error)
}

type aesGCMCipher struct {
	aead cipher.AEAD
}

// NewAESGCMCipher 根据配置主密钥派生 256 位密钥并构造 AES-GCM 加密器。
func NewAESGCMCipher(masterKey string) (Cipher, error) {
	if strings.TrimSpace(masterKey) == "" {
		return nil, errors.New("加密主密钥不能为空")
	}
	derived := sha256.Sum256([]byte(masterKey))
	block, err := aes.NewCipher(derived[:])
	if err != nil {
		return nil, fmt.Errorf("初始化 AES 算法失败: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("初始化 GCM 模式失败: %w", err)
	}
	return &aesGCMCipher{aead: aead}, nil
}

func (c *aesGCMCipher) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("生成随机初始向量失败: %w", err)
	}
	sealed := c.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func (c *aesGCMCipher) Decrypt(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", fmt.Errorf("解码密文失败: %w", err)
	}
	nonceSize := c.aead.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("密文格式不合法")
	}
	nonce, payload := raw[:nonceSize], raw[nonceSize:]
	plain, err := c.aead.Open(nil, nonce, payload, nil)
	if err != nil {
		return "", fmt.Errorf("校验或解密密文失败: %w", err)
	}
	return string(plain), nil
}
