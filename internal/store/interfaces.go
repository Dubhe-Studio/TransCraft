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
	// ErrPasswordAlreadySet 表示账号已存在本地密码，不允许通过绑定邮箱入口直接覆盖密码。
	ErrPasswordAlreadySet = errors.New("当前账号已设置密码")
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

// MemberRecord 为项目或部件成员列表聚合后的用户信息视图。
type MemberRecord struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	AvatarURL   string `json:"avatarUrl"`
	Role        string `json:"role"`
}

// ProjectGroupRecord 为项目内权限用户组的接口聚合视图。
type ProjectGroupRecord struct {
	ID          uint64   `json:"id"`
	ProjectID   uint64   `json:"projectId"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
	Members     []string `json:"members"`
}

// UserStore 定义账号、外部身份绑定与角色变更的持久化契约。
type UserStore interface {
	// Count 返回站内当前已注册账号总数，用于判断首个注册者是否应授予站点所有者权限。
	Count(ctx context.Context) (int64, error)
	// Create 直接写入账号（常用于第三方首次登录建号）；若为全站首个账号则自动赋值为 owner。
	Create(ctx context.Context, user *model.User) error
	// CreateWithIdentity 在单事务内创建账号并同时绑定外部身份，避免孤儿账号残留。
	CreateWithIdentity(ctx context.Context, user *model.User, identity *model.UserIdentity) error
	// CreateWithIdentityAndInvite 在单事务内原子校验并消费邀请码（全站首个账号豁免）、创建账号并绑定外部身份。
	CreateWithIdentityAndInvite(ctx context.Context, user *model.User, identity *model.UserIdentity, inviteCode string, requireInvite bool) error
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
	// FindIdentityByUser 查询指定用户在某个外部身份提供商下的绑定记录。
	FindIdentityByUser(ctx context.Context, userID uint64, provider string) (*model.UserIdentity, error)
	// ListIdentitiesByProvider 批量读取指定外部身份提供商的全部绑定记录，避免管理列表产生 N+1 查询。
	ListIdentitiesByProvider(ctx context.Context, provider string) ([]model.UserIdentity, error)
	// ListIdentitiesByUserIDs 批量查询指定用户集合在某个外部身份提供商下的绑定记录，用于按需解析头像并避免全表扫描或 N+1 查询。
	ListIdentitiesByUserIDs(ctx context.Context, userIDs []uint64, provider string) ([]model.UserIdentity, error)
	// LinkIdentity 建立本地账号与外部身份提供商的绑定关系。
	LinkIdentity(ctx context.Context, identity *model.UserIdentity) error
	// UpdateIdentity 刷新已绑定外部身份的登录名与头像地址，使第三方资料变更能够同步到站内展示。
	UpdateIdentity(ctx context.Context, userID uint64, provider, externalLogin, externalAvatarURL string) error
	// UnlinkIdentity 解除本地账号与指定外部身份提供商的绑定关系。
	UnlinkIdentity(ctx context.Context, userID uint64, provider string) error
	// UpdateProfile 更新用户显示名、头像与语言偏好。
	UpdateProfile(ctx context.Context, userID uint64, patch ProfilePatch) (*model.User, error)
	// UpdateEmailAndPassword 在单事务内更新用户邮箱，并在原密码为空且提供新口令哈希时设置初始登录密码。
	UpdateEmailAndPassword(ctx context.Context, userID uint64, email, passwordHash string) (*model.User, error)
	// UpdatePasswordHash 覆盖保存新口令的 Argon2id 哈希摘要。
	UpdatePasswordHash(ctx context.Context, userID uint64, passwordHash string) error
	// UpdateRole 在事务内调整用户角色，并保护全站最后一名活跃所有者不被降级。
	UpdateRole(ctx context.Context, username, role string) error
	// SetDisabled 在事务内设置或解除用户禁用状态，并保护全站最后一名活跃所有者不被禁用。
	SetDisabled(ctx context.Context, username string, disabled bool) (*model.User, error)
	// SetArchived 在事务内归档或恢复用户账号（设置或清空归档时间），并保护全站最后一名活跃所有者不被归档。
	SetArchived(ctx context.Context, username string, archived bool) (*model.User, error)
	// ListAll 按创建时间顺序返回全部注册账号（含已归档账号），用于管理后台用户列表。
	ListAll(ctx context.Context) ([]model.User, error)
	// Search 按用户名或显示名关键字模糊检索候选活跃用户（自动排除已禁用与已归档账号）。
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

// ProjectStore 定义项目配置、关注状态、成员角色与项目用户组的持久化契约。
type ProjectStore interface {
	// Create 写入新项目，并在同事务中赋予创建者 owner 成员角色与默认关注状态。
	Create(ctx context.Context, project *model.Project, creatorID uint64) error
	// FindByID 按数字主键读取项目。
	FindByID(ctx context.Context, id uint64) (*model.Project, error)
	// FindBySlug 按全站唯一地址标识读取项目。
	FindBySlug(ctx context.Context, slug string) (*model.Project, error)
	// FindByKey 支持按数字 ID 字符串或 slug 寻址项目。
	FindByKey(ctx context.Context, key string) (*model.Project, error)
	// Update 更新项目基本信息与路径掩码模板配置。
	Update(ctx context.Context, project *model.Project) error
	// Delete 删除项目并级联清理下属关注、成员、用户组与部件。
	Delete(ctx context.Context, id uint64) error
	// ListAll 按指定排序方式（name/creator/activity）返回站内全部项目。
	ListAll(ctx context.Context, sortBy string) ([]model.Project, error)
	// ListFollowed 返回指定用户当前关注的全部项目及完整关注项目编号集合。
	ListFollowed(ctx context.Context, userID uint64) ([]model.Project, error)
	// FollowedIDSet 返回用户已关注项目的 ID 映射，便于列表页面批量标注 followed。
	FollowedIDSet(ctx context.Context, userID uint64) (map[uint64]bool, error)
	// Follow 建立用户对项目的关注关联（幂等）。
	Follow(ctx context.Context, userID, projectID uint64) error
	// Unfollow 解除用户对项目的关注关联。
	Unfollow(ctx context.Context, userID, projectID uint64) error
	// IsFollowed 查询用户是否已关注指定项目。
	IsFollowed(ctx context.Context, userID, projectID uint64) (bool, error)
	// TouchContribution 更新项目最后贡献时间戳。
	TouchContribution(ctx context.Context, projectID uint64) error
	// UpdateGitHubToken 更新项目级加密 GitHub 访问令牌。
	UpdateGitHubToken(ctx context.Context, projectID uint64, encryptedToken string) error
	// FindMemberRole 查询用户在指定项目下的显式成员角色；未加入时返回空串。
	FindMemberRole(ctx context.Context, projectID, userID uint64) (string, error)
	// ListMembers 返回项目全部成员及其基本资料。
	ListMembers(ctx context.Context, projectID uint64) ([]MemberRecord, error)
	// AddMember 向项目添加成员并返回最新成员列表。
	AddMember(ctx context.Context, projectID uint64, username, role string) ([]MemberRecord, error)
	// UpdateMemberRole 更新指定项目成员的角色。
	UpdateMemberRole(ctx context.Context, projectID uint64, username, role string) error
	// RemoveMember 从项目中移除指定成员。
	RemoveMember(ctx context.Context, projectID uint64, username string) error
	// ListGroups 返回项目下全部用户组及其成员和权限列表。
	ListGroups(ctx context.Context, projectID uint64) ([]ProjectGroupRecord, error)
	// CreateGroup 新建项目用户组并返回该项目最新的完整用户组列表。
	CreateGroup(ctx context.Context, projectID uint64, name string, permissions, members []string) ([]ProjectGroupRecord, error)
	// UpdateGroup 更新指定项目用户组的名称、权限与成员列表，返回最新完整列表。
	UpdateGroup(ctx context.Context, projectID, groupID uint64, name string, permissions, members []string) ([]ProjectGroupRecord, error)
	// DeleteGroup 删除项目用户组及其成员关系。
	DeleteGroup(ctx context.Context, projectID, groupID uint64) error
	// UserHasGroupPermission 判断用户在项目内所属任一用户组是否授予指定权限标识。
	UserHasGroupPermission(ctx context.Context, projectID, userID uint64, permission string) (bool, error)
	// ManagedProjectIDs 返回用户以项目成员 owner/maintainer 身份直接管理的项目 ID 集合。
	ManagedProjectIDs(ctx context.Context, userID uint64) (map[uint64]bool, error)
}

// DirtyTranslationTarget 描述推送前快照到的单个脏译文标识与原文，用于精准清除未并发变更的脏位。
type DirtyTranslationTarget struct {
	ID         uint64
	TargetText string
}

// SourceEntryInput 描述写入源词条模板时的单条键与原文顺序。
type SourceEntryInput struct {
	Key  string
	Text string
}

// TranslationStore 定义源词条、译文、建议与同步脏位标记的持久化契约。
type TranslationStore interface {
	// SyncSourceEntries 按模板键序更新或插入源词条，并将本次模板中不再出现的旧词条标为非活跃。
	SyncSourceEntries(ctx context.Context, partID uint64, entries []SourceEntryInput) error
	// ListActiveSourceEntries 按 SortOrder 顺序返回部件当前活跃的源词条。
	ListActiveSourceEntries(ctx context.Context, partID uint64) ([]model.SourceEntry, error)
	// HasActiveSourceEntry 检查指定词条键是否存在于部件活跃源词条中。
	HasActiveSourceEntry(ctx context.Context, partID uint64, entryKey string) (bool, error)
	// ListTranslations 读取部件在指定语言下的全部译文记录。
	ListTranslations(ctx context.Context, partID uint64, langCode string) ([]model.Translation, error)
	// ListAllPartTranslations 读取部件在全部语言下的译文记录，用于进度聚合。
	ListAllPartTranslations(ctx context.Context, partID uint64) ([]model.Translation, error)
	// ListDirtyTranslations 读取部件尚待提交推送至 Git 仓库的变更译文。
	ListDirtyTranslations(ctx context.Context, partID uint64) ([]model.Translation, error)
	// CountDirtyTranslations 统计部件尚未推送至 Git 的译文条数。
	CountDirtyTranslations(ctx context.Context, partID uint64) (int64, error)
	// ClearDirty 仅在译文内容未在推送期间被二次修改时清除未推送标记。
	ClearDirty(ctx context.Context, partID uint64, targets []DirtyTranslationTarget) error
	// UpsertTranslation 插入或覆盖单条译文内容，并更新脏位与审校状态。
	UpsertTranslation(ctx context.Context, item *model.Translation) error
	// UpsertSyncedTranslations 在单事务内按语言批量合并仓库拉取译文，跳过所有本地存在未推送脏改动的条目。
	UpsertSyncedTranslations(ctx context.Context, partID uint64, langCode string, items []model.Translation) error
	// UpsertSyncedTranslation 仅在不存在本地未推送脏改动的条目时写入仓库同步译文。
	UpsertSyncedTranslation(ctx context.Context, item *model.Translation) error
	// ApproveTranslation 将非空译文标记为已批准。
	ApproveTranslation(ctx context.Context, partID uint64, langCode, entryKey string) error
	// ImportTranslations 批量导入平铺译文映射，按 overwrite 策略跳过已有内容或覆盖重审，返回导入与跳过条数。
	ImportTranslations(ctx context.Context, partID uint64, langCode string, entries map[string]string, overwrite bool, actorName, actorEmail string) (imported, skipped int, err error)
	// ListSuggestions 读取指定词条的译文建议列表。
	ListSuggestions(ctx context.Context, partID uint64, langCode, entryKey string) ([]model.TranslationSuggestion, error)
	// CountSuggestionsByPartLang 按词条键统计部件指定语言下的未处理建议数。
	CountSuggestionsByPartLang(ctx context.Context, partID uint64, langCode string) (map[string]int, error)
	// CountAllSuggestionsByPart 按语言代码统计部件全部待处理建议总数。
	CountAllSuggestionsByPart(ctx context.Context, partID uint64) (map[string]int, error)
	// CreateSuggestion 保存一条译文建议。
	CreateSuggestion(ctx context.Context, item *model.TranslationSuggestion) error
	// FindSuggestion 读取单条建议记录用于权限校对与存在性确认。
	FindSuggestion(ctx context.Context, partID uint64, langCode, entryKey string, suggestionID uint64) (*model.TranslationSuggestion, error)
	// AcceptSuggestion 在单事务内采纳建议写入译文、标为已批准与脏位并移除该建议。
	AcceptSuggestion(ctx context.Context, partID uint64, langCode, entryKey string, suggestionID uint64, actorName, actorEmail string) error
	// DeleteSuggestion 驳回并删除指定建议记录。
	DeleteSuggestion(ctx context.Context, partID uint64, langCode, entryKey string, suggestionID uint64) error
}

// PartStore 定义翻译部件、语言清单以及部件/语言级成员的持久化契约。
type PartStore interface {
	// Create 创建部件并将所属项目参考语言自动写入部件语言列表。
	Create(ctx context.Context, part *model.Part, referenceLanguage string) error
	// FindByID 按数字主键查询部件。
	FindByID(ctx context.Context, id uint64) (*model.Part, error)
	// FindBySlugs 通过项目 slug 与部件 slug 联合定位部件。
	FindBySlugs(ctx context.Context, projectSlug, partSlug string) (*model.Part, error)
	// ListByProject 查询指定项目下的全部部件列表。
	ListByProject(ctx context.Context, projectID uint64) ([]model.Part, error)
	// Update 保存部件名称、slug、VCS 配置及自定义路径覆盖。
	Update(ctx context.Context, part *model.Part) error
	// Delete 删除部件及其下属语言配置、成员与翻译数据。
	Delete(ctx context.Context, id uint64) error
	// ListLanguages 返回部件当前已开启的所有语言代码列表。
	ListLanguages(ctx context.Context, partID uint64) ([]string, error)
	// AddLanguage 为部件开启新的目标语言（幂等）。
	AddLanguage(ctx context.Context, partID uint64, langCode string) error
	// RemoveLanguage 从部件移除指定目标语言，并清理对应的语言级成员与译文记录。
	RemoveLanguage(ctx context.Context, partID uint64, langCode string) error
	// FindPartMemberRole 查询用户在指定部件下的显式角色；无记录返回空串。
	FindPartMemberRole(ctx context.Context, partID, userID uint64) (string, error)
	// ListPartMembers 返回部件级全部成员。
	ListPartMembers(ctx context.Context, partID uint64) ([]MemberRecord, error)
	// AddPartMember 添加部件级成员并返回最新成员列表。
	AddPartMember(ctx context.Context, partID uint64, username, role string) ([]MemberRecord, error)
	// UpdatePartMemberRole 调整部件级成员角色。
	UpdatePartMemberRole(ctx context.Context, partID uint64, username, role string) error
	// RemovePartMember 移除部件级成员。
	RemovePartMember(ctx context.Context, partID uint64, username string) error
	// FindLanguageMemberRole 查询用户在指定部件+语言下的显式角色；无记录返回空串。
	FindLanguageMemberRole(ctx context.Context, partID uint64, langCode string, userID uint64) (string, error)
	// ListLanguageMembers 返回部件下某具体语言的成员列表。
	ListLanguageMembers(ctx context.Context, partID uint64, langCode string) ([]MemberRecord, error)
	// AddLanguageMember 向指定语言添加校对或译者，并返回最新成员列表。
	AddLanguageMember(ctx context.Context, partID uint64, langCode, username, role string) ([]MemberRecord, error)
	// UpdateLanguageMemberRole 更新指定语言下的成员角色。
	UpdateLanguageMemberRole(ctx context.Context, partID uint64, langCode, username, role string) error
	// RemoveLanguageMember 从指定语言移除成员。
	RemoveLanguageMember(ctx context.Context, partID uint64, langCode, username string) error
	// UpdateSyncState 更新部件最近一次 Git 同步状态、提交哈希与 PR 链接信息。
	UpdateSyncState(ctx context.Context, partID uint64, commit, status, errMsg, prURL string, prNumber int) error
	// UpdateGitHubToken 更新部件级加密 GitHub 访问令牌。
	UpdateGitHubToken(ctx context.Context, partID uint64, encryptedToken string) error
}

// MigrationTaskStore 定义 Weblate 迁移任务历史与进度的持久化契约。
type MigrationTaskStore interface {
	// Create 插入新的迁移任务记录。
	Create(ctx context.Context, task *model.MigrationTask) error
	// Save 保存迁移任务最新状态与明细进度。
	Save(ctx context.Context, task *model.MigrationTask) error
	// FindByID 按任务编号读取记录。
	FindByID(ctx context.Context, id string) (*model.MigrationTask, error)
	// Latest 返回最近一次提交的迁移任务；无历史记录时返回 nil, nil。
	Latest(ctx context.Context) (*model.MigrationTask, error)
	// MarkStaleRunningFailed 将服务重启前意外中断的 running 状态任务标为 failed，以便重新提交重试。
	MarkStaleRunningFailed(ctx context.Context) error
}
