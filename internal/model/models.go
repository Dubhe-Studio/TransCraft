// Package model 定义持久化至关系型数据库的核心实体结构与自动迁移入口。
package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"
)

// StringSlice 以 JSON 字符串持久化字符串列表，保证 MySQL、PostgreSQL 与 SQLite 行为一致。
type StringSlice []string

// Value 实现 database/sql/driver.Valuer，确保空切片也序列化为合法 JSON 数组。
func (s StringSlice) Value() (driver.Value, error) {
	items := []string(s)
	if items == nil {
		items = []string{}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return nil, fmt.Errorf("编码字符串列表失败: %w", err)
	}
	return string(raw), nil
}

// Scan 实现 sql.Scanner，将文本或字节列反序列化为非 nil 字符串切片。
func (s *StringSlice) Scan(value any) error {
	if value == nil {
		*s = []string{}
		return nil
	}
	var raw []byte
	switch v := value.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return errors.New("不支持的字符串列表存储类型")
	}
	if len(raw) == 0 {
		*s = []string{}
		return nil
	}
	var decoded []string
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return fmt.Errorf("解码字符串列表失败: %w", err)
	}
	if decoded == nil {
		decoded = []string{}
	}
	*s = decoded
	return nil
}

// User 表示平台注册账号或第三方登录关联账号。
type User struct {
	ID                 uint64      `gorm:"primaryKey;autoIncrement"`
	Username           string      `gorm:"size:64;uniqueIndex;not null"`
	Email              string      `gorm:"size:255;uniqueIndex;not null"`
	PasswordHash       string      `gorm:"size:255;not null"`
	DisplayName        string      `gorm:"size:128;not null"`
	AvatarURL          string      `gorm:"size:512;not null;default:''"`
	Role               string      `gorm:"size:16;not null;default:'user'"`
	Disabled           bool        `gorm:"not null;default:false"`
	ArchivedAt         *time.Time  `gorm:"index"`
	PrimaryLanguage    string      `gorm:"size:32;not null;default:'zh_cn'"`
	SecondaryLanguages StringSlice `gorm:"type:text;not null"`
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// UserIdentity 维护站内用户与外部身份提供商（如 GitHub）的绑定关系；同一用户在同一提供商下仅允许绑定一个外部账号。
type UserIdentity struct {
	ID                uint64 `gorm:"primaryKey;autoIncrement"`
	UserID            uint64 `gorm:"uniqueIndex:idx_user_provider;not null"`
	Provider          string `gorm:"size:32;uniqueIndex:idx_provider_external;uniqueIndex:idx_user_provider;not null"`
	ExternalID        string `gorm:"size:128;uniqueIndex:idx_provider_external;not null"`
	ExternalLogin     string `gorm:"size:128;not null"`
	ExternalAvatarURL string `gorm:"size:512;not null;default:''"`
	CreatedAt         time.Time
}

// GitHubAvatarURL 返回绑定记录对应的 GitHub 头像地址；旧数据尚未保存头像链接时回退到 GitHub 按用户编号提供的头像入口。
func GitHubAvatarURL(externalID, externalAvatarURL string) string {
	if trimmed := strings.TrimSpace(externalAvatarURL); trimmed != "" {
		return trimmed
	}
	if id := strings.TrimSpace(externalID); id != "" {
		return "https://avatars.githubusercontent.com/u/" + url.PathEscape(id)
	}
	return ""
}

// ResolveAvatarURL 解析最终对外展示的用户头像地址：优先采用用户自定义头像，留空时回退至已绑定的 GitHub 头像。
func ResolveAvatarURL(customAvatarURL, githubExternalID, githubAvatarURL string) string {
	if trimmed := strings.TrimSpace(customAvatarURL); trimmed != "" {
		return trimmed
	}
	return GitHubAvatarURL(githubExternalID, githubAvatarURL)
}

// InviteCode 表示管理员签发的注册邀请码，UsedBy 非空时代表已被消耗。
type InviteCode struct {
	ID        uint64 `gorm:"primaryKey;autoIncrement"`
	Code      string `gorm:"size:64;uniqueIndex;not null"`
	CreatedBy uint64 `gorm:"not null"`
	UsedBy    string `gorm:"size:64;not null;default:''"`
	UsedAt    *time.Time
	CreatedAt time.Time
}

// SiteSetting 以键值 JSON 形式存储站点级动态配置。
type SiteSetting struct {
	Key       string `gorm:"primaryKey;size:64"`
	Value     string `gorm:"type:text;not null"`
	UpdatedAt time.Time
}

// SiteGroup 表示站点级展示分组。
type SiteGroup struct {
	ID        uint64 `gorm:"primaryKey;autoIncrement"`
	Name      string `gorm:"size:128;uniqueIndex;not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// SiteGroupMember 维护站点级用户组与用户之间的多对多关联。
type SiteGroupMember struct {
	GroupID uint64 `gorm:"primaryKey"`
	UserID  uint64 `gorm:"primaryKey"`
}

// Project 表示平台下的一个国际化翻译项目。
type Project struct {
	ID                   uint64 `gorm:"primaryKey;autoIncrement"`
	Slug                 string `gorm:"size:64;uniqueIndex;not null"`
	Name                 string `gorm:"size:128;not null"`
	Namespace            string `gorm:"size:128;not null"`
	Description          string `gorm:"type:text;not null"`
	FileMask             string `gorm:"size:512;not null;default:''"`
	TemplatePath         string `gorm:"size:512;not null;default:''"`
	ReferenceLanguage    string `gorm:"size:32;not null;default:'en_us'"`
	CreatedByUserID      uint64 `gorm:"index;not null"`
	CreatedBy            string `gorm:"size:64;not null"`
	LastContributionAt   *time.Time
	GitHubTokenEncrypted string `gorm:"column:github_token_encrypted;type:text;not null"`
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// ProjectFollow 记录用户关注的项目关联。
type ProjectFollow struct {
	UserID    uint64 `gorm:"primaryKey"`
	ProjectID uint64 `gorm:"primaryKey;index"`
	CreatedAt time.Time
}

// ProjectMember 维护用户在项目中的管理或翻译角色。
type ProjectMember struct {
	ProjectID uint64 `gorm:"primaryKey"`
	UserID    uint64 `gorm:"primaryKey;index"`
	Role      string `gorm:"size:32;not null"`
}

// ProjectGroup 表示项目内的权限用户组（如携带 approve 批准权限）。
type ProjectGroup struct {
	ID          uint64      `gorm:"primaryKey;autoIncrement"`
	ProjectID   uint64      `gorm:"uniqueIndex:idx_proj_group_name;not null"`
	Name        string      `gorm:"size:128;uniqueIndex:idx_proj_group_name;not null"`
	Permissions StringSlice `gorm:"type:text;not null"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ProjectGroupMember 维护项目级用户组与用户的归属关系。
type ProjectGroupMember struct {
	GroupID uint64 `gorm:"primaryKey"`
	UserID  uint64 `gorm:"primaryKey;index"`
}

// Part 表示项目下关联版本库资产命名空间的一个翻译部件。
type Part struct {
	ID                   uint64 `gorm:"primaryKey;autoIncrement"`
	ProjectID            uint64 `gorm:"uniqueIndex:idx_proj_part_slug;not null"`
	Slug                 string `gorm:"size:64;uniqueIndex:idx_proj_part_slug;not null"`
	Name                 string `gorm:"size:128;not null"`
	Namespace            string `gorm:"size:128;not null"`
	RepoURL              string `gorm:"size:512;not null;default:''"`
	Branch               string `gorm:"size:128;not null;default:'main'"`
	PushMode             string `gorm:"size:16;not null;default:''"`
	PRForkMode           string `gorm:"size:16;not null;default:''"`
	ForkOwner            string `gorm:"size:128;not null;default:''"`
	ForkBranch           string `gorm:"size:128;not null;default:''"`
	FileMask             string `gorm:"size:512;not null;default:''"`
	TemplatePath         string `gorm:"size:512;not null;default:''"`
	GitHubTokenEncrypted string `gorm:"column:github_token_encrypted;type:text;not null"`
	LastSyncedCommit     string `gorm:"size:64;not null;default:''"`
	LastSyncedAt         *time.Time
	LastSyncStatus       string `gorm:"size:32;not null;default:''"`
	LastSyncError        string `gorm:"type:text;not null"`
	PullRequestURL       string `gorm:"size:512;not null;default:''"`
	PullRequestNumber    int    `gorm:"not null;default:0"`
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// PartLanguage 记录部件已启用的目标语言集合。
type PartLanguage struct {
	PartID       uint64 `gorm:"primaryKey"`
	LanguageCode string `gorm:"primaryKey;size:32"`
	CreatedAt    time.Time
}

// PartMember 维护部件级成员角色（maintainer / translator）。
type PartMember struct {
	PartID uint64 `gorm:"primaryKey"`
	UserID uint64 `gorm:"primaryKey;index"`
	Role   string `gorm:"size:32;not null"`
}

// LanguageMember 维护部件下具体语言的校对或翻译成员角色。
type LanguageMember struct {
	PartID       uint64 `gorm:"primaryKey"`
	LanguageCode string `gorm:"primaryKey;size:32"`
	UserID       uint64 `gorm:"primaryKey;index"`
	Role         string `gorm:"size:32;not null"`
}

// SourceEntry 存储参考语言模板提取出的源词条及其原始顺序。
type SourceEntry struct {
	ID         uint64 `gorm:"primaryKey;autoIncrement"`
	PartID     uint64 `gorm:"uniqueIndex:idx_source_part_key;not null"`
	EntryKey   string `gorm:"size:191;uniqueIndex:idx_source_part_key;not null"`
	SourceText string `gorm:"type:text;not null"`
	SortOrder  int    `gorm:"not null;default:0"`
	Active     bool   `gorm:"not null;default:true"`
	UpdatedAt  time.Time
}

// Translation 存储某部件在特定目标语言下单个词条的当前译文与审校同步状态。
type Translation struct {
	ID             uint64 `gorm:"primaryKey;autoIncrement"`
	PartID         uint64 `gorm:"uniqueIndex:idx_trans_part_lang_key;not null"`
	LanguageCode   string `gorm:"size:32;uniqueIndex:idx_trans_part_lang_key;not null"`
	EntryKey       string `gorm:"size:191;uniqueIndex:idx_trans_part_lang_key;not null"`
	TargetText     string `gorm:"type:text;not null"`
	Approved       bool   `gorm:"not null;default:false"`
	Dirty          bool   `gorm:"index;not null;default:false"`
	UpdatedBy      string `gorm:"size:64;not null;default:''"`
	UpdatedByEmail string `gorm:"size:255;not null;default:''"`
	UpdatedAt      time.Time
}

// TranslationSuggestion 存储等待审校人员采纳或驳回的译文建议。
type TranslationSuggestion struct {
	ID           uint64 `gorm:"primaryKey;autoIncrement"`
	PartID       uint64 `gorm:"index:idx_sugg_lookup;not null"`
	LanguageCode string `gorm:"size:32;index:idx_sugg_lookup;not null"`
	EntryKey     string `gorm:"size:191;index:idx_sugg_lookup;not null"`
	UserID       uint64 `gorm:"not null"`
	Username     string `gorm:"size:64;not null"`
	DisplayName  string `gorm:"size:128;not null"`
	Text         string `gorm:"type:text;not null"`
	CreatedAt    time.Time
}

// MigrationTask 记录 Weblate 在线迁移任务进度与各部件执行明细（绝不落盘 API 令牌）。
type MigrationTask struct {
	ID                  string     `gorm:"primaryKey;size:64"`
	SourceURL           string     `gorm:"size:512;not null"`
	Status              string     `gorm:"size:32;not null"`
	TotalItems          int        `gorm:"not null;default:0"`
	CompletedItems      int        `gorm:"not null;default:0"`
	ImportedProjects    int        `gorm:"not null;default:0"`
	ImportedParts       int        `gorm:"not null;default:0"`
	ImportedStrings     int        `gorm:"not null;default:0"`
	ImportedSuggestions int        `gorm:"not null;default:0"`
	ImportedUsers       int        `gorm:"not null;default:0"`
	ItemsJSON           string     `gorm:"type:text;not null"`
	OptionsJSON         string     `gorm:"type:text;not null"`
	StartedAt           time.Time  `gorm:"not null"`
	FinishedAt          *time.Time
	CreatedAt           time.Time
}

// AutoMigrate 执行核心基础实体的数据库表结构迁移。
func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&User{},
		&UserIdentity{},
		&InviteCode{},
		&SiteSetting{},
		&SiteGroup{},
		&SiteGroupMember{},
		&Project{},
		&ProjectFollow{},
		&ProjectMember{},
		&ProjectGroup{},
		&ProjectGroupMember{},
		&Part{},
		&PartLanguage{},
		&PartMember{},
		&LanguageMember{},
		&SourceEntry{},
		&Translation{},
		&TranslationSuggestion{},
		&MigrationTask{},
	)
}
