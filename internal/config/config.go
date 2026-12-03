// Package config 负责加载与校验服务运行所需的配置。
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Server 配置 HTTP 服务监听参数与外部访问地址。
type Server struct {
	Address      string `yaml:"address"`
	PublicURL    string `yaml:"public_url"`
	TrustedProxy bool   `yaml:"trusted_proxy"`
}

// Database 配置数据库连接，Driver 决定使用 MySQL 还是 PostgreSQL。
type Database struct {
	Driver string `yaml:"driver"`
	DSN    string `yaml:"dsn"`
}

// Redis 配置缓存连接参数。
type Redis struct {
	Address  string `yaml:"address"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

// Security 配置凭证加密与登录会话有效期。
type Security struct {
	EncryptionKey   string `yaml:"encryption_key"`
	SessionTTLHours int    `yaml:"session_ttl_hours"`
}

// SMTP 配置邮箱验证码发送服务；Host 留空时验证码仅输出到服务端日志。
type SMTP struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	From     string `yaml:"from"`
	UseTLS   bool   `yaml:"use_tls"`
}

// Git 配置翻译仓库本地工作区及默认提交身份与推送凭证。
type Git struct {
	WorkspaceDir string `yaml:"workspace_dir"`
	AuthorName   string `yaml:"author_name"`
	AuthorEmail  string `yaml:"author_email"`
	GitHubToken  string `yaml:"github_token"`
}

// Config 聚合服务的全部配置项。
type Config struct {
	Server   Server   `yaml:"server"`
	Database Database `yaml:"database"`
	Redis    Redis    `yaml:"redis"`
	Security Security `yaml:"security"`
	SMTP     SMTP     `yaml:"smtp"`
	Git      Git      `yaml:"git"`
}

func applyEnvString(target *string, key string) {
	if val, ok := os.LookupEnv(key); ok {
		*target = strings.TrimSpace(val)
	}
}

func applyEnvInt(target *int, key string) error {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("环境变量 %s 整数解析失败: %w", key, err)
	}
	*target = parsed
	return nil
}

func applyEnvBool(target *bool, key string) error {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	parsed, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("环境变量 %s 布尔值解析失败: %w", key, err)
	}
	*target = parsed
	return nil
}

func applyEnvOverrides(cfg *Config) error {
	applyEnvString(&cfg.Server.Address, "TRANSCRAFT_SERVER_ADDR")
	applyEnvString(&cfg.Server.PublicURL, "TRANSCRAFT_PUBLIC_URL")
	if err := applyEnvBool(&cfg.Server.TrustedProxy, "TRANSCRAFT_TRUSTED_PROXY"); err != nil {
		return err
	}

	applyEnvString(&cfg.Database.Driver, "TRANSCRAFT_DB_DRIVER")
	applyEnvString(&cfg.Database.DSN, "TRANSCRAFT_DB_DSN")

	applyEnvString(&cfg.Redis.Address, "TRANSCRAFT_REDIS_ADDR")
	applyEnvString(&cfg.Redis.Password, "TRANSCRAFT_REDIS_PASSWORD")
	if err := applyEnvInt(&cfg.Redis.DB, "TRANSCRAFT_REDIS_DB"); err != nil {
		return err
	}

	applyEnvString(&cfg.Security.EncryptionKey, "TRANSCRAFT_ENCRYPTION_KEY")
	if err := applyEnvInt(&cfg.Security.SessionTTLHours, "TRANSCRAFT_SESSION_TTL_HOURS"); err != nil {
		return err
	}

	applyEnvString(&cfg.SMTP.Host, "TRANSCRAFT_SMTP_HOST")
	if err := applyEnvInt(&cfg.SMTP.Port, "TRANSCRAFT_SMTP_PORT"); err != nil {
		return err
	}
	applyEnvString(&cfg.SMTP.Username, "TRANSCRAFT_SMTP_USERNAME")
	applyEnvString(&cfg.SMTP.Password, "TRANSCRAFT_SMTP_PASSWORD")
	applyEnvString(&cfg.SMTP.From, "TRANSCRAFT_SMTP_FROM")
	if err := applyEnvBool(&cfg.SMTP.UseTLS, "TRANSCRAFT_SMTP_USE_TLS"); err != nil {
		return err
	}

	applyEnvString(&cfg.Git.WorkspaceDir, "TRANSCRAFT_GIT_WORKSPACE")
	applyEnvString(&cfg.Git.AuthorName, "TRANSCRAFT_GIT_AUTHOR_NAME")
	applyEnvString(&cfg.Git.AuthorEmail, "TRANSCRAFT_GIT_AUTHOR_EMAIL")
	applyEnvString(&cfg.Git.GitHubToken, "TRANSCRAFT_GITHUB_TOKEN")
	return nil
}

// Load 从指定路径读取 YAML 配置、合并环境变量覆盖并做基础校验。
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件失败: %w", err)
	}
	cfg := &Config{}
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}
	if err := applyEnvOverrides(cfg); err != nil {
		return nil, err
	}
	if cfg.Server.Address == "" {
		return nil, fmt.Errorf("配置缺失: server.address")
	}
	switch cfg.Database.Driver {
	case "mysql", "postgres":
	default:
		return nil, fmt.Errorf("不支持的数据库驱动: %q（仅支持 mysql / postgres）", cfg.Database.Driver)
	}
	if cfg.Database.DSN == "" {
		return nil, fmt.Errorf("配置缺失: database.dsn")
	}
	if cfg.Redis.Address == "" {
		return nil, fmt.Errorf("配置缺失: redis.address")
	}
	if cfg.Security.EncryptionKey == "" {
		return nil, fmt.Errorf("配置缺失: security.encryption_key")
	}
	if cfg.Security.SessionTTLHours <= 0 {
		cfg.Security.SessionTTLHours = 168
	}
	if cfg.SMTP.Port <= 0 {
		cfg.SMTP.Port = 587
	}
	if cfg.Git.WorkspaceDir == "" {
		cfg.Git.WorkspaceDir = "./data/repos"
	}
	if cfg.Git.AuthorName == "" {
		cfg.Git.AuthorName = "TransCraft"
	}
	if cfg.Git.AuthorEmail == "" {
		cfg.Git.AuthorEmail = "bot@transcraft.local"
	}
	return cfg, nil
}
