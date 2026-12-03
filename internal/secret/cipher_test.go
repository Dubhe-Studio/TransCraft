package secret

import (
	"strings"
	"testing"
)

func TestNewAESGCMCipherEmptyKey(t *testing.T) {
	if _, err := NewAESGCMCipher("   "); err == nil {
		t.Fatal("空主密钥应返回错误")
	}
}

func TestAESGCMCipherRoundTripAndTamper(t *testing.T) {
	c, err := NewAESGCMCipher("unit-test-master-key")
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}

	emptyEnc, err := c.Encrypt("")
	if err != nil || emptyEnc != "" {
		t.Fatalf("空串加密应原样返回，got (%q, %v)", emptyEnc, err)
	}
	emptyDec, err := c.Decrypt("")
	if err != nil || emptyDec != "" {
		t.Fatalf("空串解密应原样返回，got (%q, %v)", emptyDec, err)
	}

	plain := "ghp_secret_token_value_12345"
	enc1, err := c.Encrypt(plain)
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	enc2, err := c.Encrypt(plain)
	if err != nil {
		t.Fatalf("第二次加密失败: %v", err)
	}
	if enc1 == plain || enc1 == enc2 {
		t.Fatal("相同明文每次加密应产出不同的密文")
	}

	dec, err := c.Decrypt(enc1)
	if err != nil || dec != plain {
		t.Fatalf("解密结果不匹配: got (%q, %v), want %q", dec, err, plain)
	}

	// 篡改密文末尾字节应触发 GCM 认证失败
	tampered := enc1[:len(enc1)-2] + "AA"
	if strings.EqualFold(tampered, enc1) {
		tampered = enc1[:len(enc1)-2] + "BB"
	}
	if _, err := c.Decrypt(tampered); err == nil {
		t.Fatal("篡改密文应拒绝解密")
	}

	other, err := NewAESGCMCipher("wrong-master-key")
	if err != nil {
		t.Fatalf("构造另一加密器失败: %v", err)
	}
	if _, err := other.Decrypt(enc1); err == nil {
		t.Fatal("使用错误主密钥应解密失败")
	}
}
