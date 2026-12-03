// Package model 定义持久化至关系型数据库的核心实体结构与自动迁移入口。
package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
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
	PrimaryLanguage    string      `gorm:"size:32;not null;default:'zh_cn'"`
	SecondaryLanguages StringSlice `gorm:"type:text;not null"`
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// UserIdentity 维护站内用户与外部身份提供商（如 GitHub）的一对多绑定关系。
type UserIdentity struct {
	ID            uint64 `gorm:"primaryKey;autoIncrement"`
	UserID        uint64 `gorm:"index;not null"`
	Provider      string `gorm:"size:32;uniqueIndex:idx_provider_external;not null"`
	ExternalID    string `gorm:"size:128;uniqueIndex:idx_provider_external;not null"`
	ExternalLogin string `gorm:"size:128;not null"`
	CreatedAt     time.Time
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

// AutoMigrate 执行核心基础实体的数据库表结构迁移。
func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&User{},
		&UserIdentity{},
		&InviteCode{},
		&SiteSetting{},
		&SiteGroup{},
		&SiteGroupMember{},
	)
}
