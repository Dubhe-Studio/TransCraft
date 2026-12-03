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

func TestLoadEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "base.yaml")
	raw := `server:
  address: "127.0.0.1:8080"
database:
  driver: "postgres"
  dsn: "host=127.0.0.1"
redis:
  address: "127.0.0.1:6379"
security:
  encryption_key: "file-key"
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("写入临时配置失败: %v", err)
	}

	t.Setenv("TRANSCRAFT_SERVER_ADDR", "0.0.0.0:9090")
	t.Setenv("TRANSCRAFT_PUBLIC_URL", "https://i18n.example.com")
	t.Setenv("TRANSCRAFT_TRUSTED_PROXY", "true")
	t.Setenv("TRANSCRAFT_ENCRYPTION_KEY", "env-override-key")
	t.Setenv("TRANSCRAFT_SESSION_TTL_HOURS", "72")
	t.Setenv("TRANSCRAFT_GITHUB_TOKEN", "ghp_env_token")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("环境变量覆盖加载失败: %v", err)
	}
	if cfg.Server.Address != "0.0.0.0:9090" || !cfg.Server.TrustedProxy || cfg.Server.PublicURL != "https://i18n.example.com" {
		t.Fatalf("服务配置覆盖异常: %+v", cfg.Server)
	}
	if cfg.Security.EncryptionKey != "env-override-key" || cfg.Security.SessionTTLHours != 72 || cfg.Git.GitHubToken != "ghp_env_token" {
		t.Fatalf("安全与 Git 环境变量覆盖异常: sec=%+v git=%+v", cfg.Security, cfg.Git)
	}

	t.Run("invalid int env", func(t *testing.T) {
		t.Setenv("TRANSCRAFT_REDIS_DB", "not-an-int")
		if _, err := Load(path); err == nil {
			t.Fatal("非法整数环境变量应显式报错")
		}
	})

	t.Run("invalid bool env", func(t *testing.T) {
		t.Setenv("TRANSCRAFT_REDIS_DB", "0")
		t.Setenv("TRANSCRAFT_TRUSTED_PROXY", "not-a-bool")
		if _, err := Load(path); err == nil {
			t.Fatal("非法布尔环境变量应显式报错")
		}
	})
}
