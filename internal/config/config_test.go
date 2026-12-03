package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsAndRequiredFields(t *testing.T) {
	dir := t.TempDir()
	validPath := filepath.Join(dir, "valid.yaml")
	raw := `server:
  address: "127.0.0.1:8080"
database:
  driver: "postgres"
  dsn: "host=127.0.0.1 dbname=transcraft"
redis:
  address: "127.0.0.1:6379"
security:
  encryption_key: "test-secret-key"
`
	if err := os.WriteFile(validPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("写入临时配置失败: %v", err)
	}
	cfg, err := Load(validPath)
	if err != nil {
		t.Fatalf("加载合法配置失败: %v", err)
	}
	if cfg.Security.SessionTTLHours != 168 || cfg.SMTP.Port != 587 || cfg.Git.WorkspaceDir != "./data/repos" {
		t.Fatalf("默认值填充异常: %+v", cfg)
	}

	missingKeyPath := filepath.Join(dir, "missing_key.yaml")
	badRaw := `server:
  address: "127.0.0.1:8080"
database:
  driver: "mysql"
  dsn: "dsn"
redis:
  address: "127.0.0.1:6379"
`
	if err := os.WriteFile(missingKeyPath, []byte(badRaw), 0o600); err != nil {
		t.Fatalf("写入缺失密钥配置失败: %v", err)
	}
	if _, err := Load(missingKeyPath); err == nil {
		t.Fatal("缺少 security.encryption_key 时应返回错误")
	}
}
