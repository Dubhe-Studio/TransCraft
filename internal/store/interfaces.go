// Package store 定义持久化仓储契约与基于 GORM 的关系型数据库实现。
package store

import (
	"context"
	"errors"

	"transcraft/internal/model"
)

var (
	// ErrNotFound 表示目标记录不存在或关联用户名未找到。
	ErrNotFound = errors.New("记录不存在")
	// ErrConflict 表示唯一键冲突（如用户名、邮箱或用户组名称已存在）。
	ErrConflict = errors.New("记录已存在")
	// ErrInvalidInvite 表示邀请码不存在或已被其他账号消耗。
	ErrInvalidInvite = errors.New("邀请码无效或已被使用")
	// ErrLastOwner 表示站点至少需保留一名 owner，拒绝将最后一名所有者降级。
	ErrLastOwner = errors.New("必须保留至少一名站点所有者")
)

// ProfilePatch 描述用户主动更新个人资料时允许修改的字段。
type ProfilePatch struct {
	DisplayName        string
	AvatarURL          string
	PrimaryLanguage    string
	SecondaryLanguages []string
}

// SiteGroupRecord 为管理接口聚合后的站点用户组视图，直接携带成员用户名列表。
type SiteGroupRecord struct {
	ID      uint64   `json:"id"`
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

// UserStore 定义账号、外部身份绑定与角色变更的持久化契约。
type UserStore interface {
	// Count 返回站内当前已注册账号总数，用于判断首个注册者是否应授予站点所有者权限。
	Count(ctx context.Context) (int64, error)
	// Create 直接写入账号（常用于第三方首次登录建号）；若为全站首个账号则自动赋值为 owner。
	Create(ctx context.Context, user *model.User) error
	// CreateWithIdentity 在单事务内创建账号并同时绑定外部身份，避免孤儿账号残留。
	CreateWithIdentity(ctx context.Context, user *model.User, identity *model.UserIdentity) error
	// CreateWithInvite 在单事务内原子校验并消费邀请码，同时创建账号。
	CreateWithInvite(ctx context.Context, user *model.User, inviteCode string, requireInvite bool) error
	// FindByID 按主键查询用户。
	FindByID(ctx context.Context, id uint64) (*model.User, error)
	// FindByUsername 按用户名精确查询用户。
	FindByUsername(ctx context.Context, username string) (*model.User, error)
	// FindByEmail 按邮箱地址精确查询用户。
	FindByEmail(ctx context.Context, email string) (*model.User, error)
	// FindByAccount 支持用户名或邮箱两种账号标识查询用户。
	FindByAccount(ctx context.Context, account string) (*model.User, error)
	// FindByIdentity 通过外部身份提供商及外部账号 ID 查找已绑定的本地用户。
	FindByIdentity(ctx context.Context, provider, externalID string) (*model.User, error)
	// LinkIdentity 建立本地账号与外部身份提供商的绑定关系。
	LinkIdentity(ctx context.Context, identity *model.UserIdentity) error
	// UpdateProfile 更新用户显示名、头像与语言偏好。
	UpdateProfile(ctx context.Context, userID uint64, patch ProfilePatch) (*model.User, error)
	// UpdatePasswordHash 覆盖保存新口令的 Argon2id 哈希摘要。
	UpdatePasswordHash(ctx context.Context, userID uint64, passwordHash string) error
	// UpdateRole 在事务内调整用户角色，并保护全站最后一名所有者不被降级。
	UpdateRole(ctx context.Context, username, role string) error
	// ListAll 按创建时间顺序返回全部注册账号，用于管理后台用户列表。
	ListAll(ctx context.Context) ([]model.User, error)
	// Search 按用户名或显示名关键字模糊检索候选用户。
	Search(ctx context.Context, keyword string) ([]model.User, error)
}

// AdminStore 定义站点动态设置、邀请码与站点用户组的持久化契约。
type AdminStore interface {
	// GetSetting 读取指定键的原始设置值；未配置时返回空字符串与 found=false。
	GetSetting(ctx context.Context, key string) (value string, found bool, err error)
	// SetSetting 插入或覆盖指定键的设置值。
	SetSetting(ctx context.Context, key, value string) error
	// ListInvites 返回全部邀请码记录（按创建时间倒序或ID顺序）。
	ListInvites(ctx context.Context) ([]model.InviteCode, error)
	// CreateInvite 持久化一条新生成的邀请码记录。
	CreateInvite(ctx context.Context, invite *model.InviteCode) error
	// DeleteInvite 按邀请码文本移除记录。
	DeleteInvite(ctx context.Context, code string) error
	// ListSiteGroups 返回站点用户组及其全部成员用户名。
	ListSiteGroups(ctx context.Context) ([]SiteGroupRecord, error)
	// CreateSiteGroup 新增站点用户组与成员关联，并返回最新的用户组完整列表。
	CreateSiteGroup(ctx context.Context, name string, members []string) ([]SiteGroupRecord, error)
	// UpdateSiteGroup 全量更新指定站点用户组的名称和成员列表，并返回最新列表。
	UpdateSiteGroup(ctx context.Context, id uint64, name string, members []string) ([]SiteGroupRecord, error)
	// DeleteSiteGroup 删除站点用户组及其成员关联记录。
	DeleteSiteGroup(ctx context.Context, id uint64) error
}
