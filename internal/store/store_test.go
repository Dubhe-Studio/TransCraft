package store

import (
	"context"
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"transcraft/internal/model"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开内存 SQLite 失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("数据库迁移失败: %v", err)
	}
	return db
}

func TestUserStoreFirstOwnerInviteAndLastOwnerGuard(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	users := NewUserStore(db)
	admin := NewAdminStore(db)

	// 首个注册用户在开启邀请码要求时也应免邀请码且自动成为 owner
	first := &model.User{
		Username:     "founder",
		Email:        "founder@example.com",
		PasswordHash: "hash1",
		DisplayName:  "创始人",
	}
	if err := users.CreateWithInvite(ctx, first, "", true); err != nil {
		t.Fatalf("创建首个用户失败: %v", err)
	}
	if first.Role != "owner" {
		t.Fatalf("首个用户角色 = %q，期望 owner", first.Role)
	}

	// 第二个用户缺少邀请码应被拒绝
	second := &model.User{
		Username:     "bob",
		Email:        "bob@example.com",
		PasswordHash: "hash2",
		DisplayName:  "Bob",
	}
	if err := users.CreateWithInvite(ctx, second, "", true); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("缺少邀请码期望 ErrInvalidInvite，got %v", err)
	}

	// 创建邀请码并成功消费
	if err := admin.CreateInvite(ctx, &model.InviteCode{Code: "INV-0001", CreatedBy: first.ID}); err != nil {
		t.Fatalf("生成邀请码失败: %v", err)
	}
	if err := users.CreateWithInvite(ctx, second, "INV-0001", true); err != nil {
		t.Fatalf("使用有效邀请码注册失败: %v", err)
	}
	if second.Role != "user" {
		t.Fatalf("普通注册用户角色 = %q，期望 user", second.Role)
	}

	// 同一邀请码不可重复使用
	third := &model.User{
		Username:     "carol",
		Email:        "carol@example.com",
		PasswordHash: "hash3",
		DisplayName:  "Carol",
	}
	if err := users.CreateWithInvite(ctx, third, "INV-0001", true); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("重复使用邀请码期望 ErrInvalidInvite，got %v", err)
	}

	// 仅剩一名 owner 时禁止降级
	if err := users.UpdateRole(ctx, "founder", "user"); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("降级唯一 owner 期望 ErrLastOwner，got %v", err)
	}

	// 提升第二名 owner 后允许将原 owner 调整为 admin
	if err := users.UpdateRole(ctx, "bob", "owner"); err != nil {
		t.Fatalf("提升 bob 为 owner 失败: %v", err)
	}
	if err := users.UpdateRole(ctx, "founder", "admin"); err != nil {
		t.Fatalf("调整 founder 角色失败: %v", err)
	}
}

func TestAdminStoreSettingsAndSiteGroups(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	users := NewUserStore(db)
	admin := NewAdminStore(db)

	if err := users.Create(ctx, &model.User{Username: "alice", Email: "a@example.com", PasswordHash: "h", DisplayName: "Alice"}); err != nil {
		t.Fatalf("创建 alice 失败: %v", err)
	}
	if err := users.Create(ctx, &model.User{Username: "bob", Email: "b@example.com", PasswordHash: "h", DisplayName: "Bob"}); err != nil {
		t.Fatalf("创建 bob 失败: %v", err)
	}

	if _, found, err := admin.GetSetting(ctx, "site.links"); err != nil || found {
		t.Fatalf("未设置的键应返回 found=false，got (%v, %v)", found, err)
	}
	if err := admin.SetSetting(ctx, "site.links", `{"docs":"https://example.com"}`); err != nil {
		t.Fatalf("写入站点设置失败: %v", err)
	}
	if err := admin.SetSetting(ctx, "site.links", `{"docs":"https://docs.example.com"}`); err != nil {
		t.Fatalf("覆盖站点设置失败: %v", err)
	}
	val, found, err := admin.GetSetting(ctx, "site.links")
	if err != nil || !found || val != `{"docs":"https://docs.example.com"}` {
		t.Fatalf("读取覆盖设置异常: got (%q, %v, %v)", val, found, err)
	}

	// 创建用户组时若包含不存在的成员应拒绝并保持事务一致
	if _, err := admin.CreateSiteGroup(ctx, "坏组", []string{"ghost"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("包含不存在成员时应返回 ErrNotFound，got %v", err)
	}

	groups, err := admin.CreateSiteGroup(ctx, "核心校对组", []string{"alice", "bob", "alice"})
	if err != nil {
		t.Fatalf("创建用户组失败: %v", err)
	}
	if len(groups) != 1 || groups[0].Name != "核心校对组" || len(groups[0].Members) != 2 {
		t.Fatalf("用户组创建返回异常: %+v", groups)
	}

	updated, err := admin.UpdateSiteGroup(ctx, groups[0].ID, "精简组", []string{"bob"})
	if err != nil {
		t.Fatalf("更新用户组失败: %v", err)
	}
	if len(updated[0].Members) != 1 || updated[0].Members[0] != "bob" {
		t.Fatalf("更新用户组成员异常: %+v", updated[0].Members)
	}

	if err := admin.DeleteSiteGroup(ctx, groups[0].ID); err != nil {
		t.Fatalf("删除用户组失败: %v", err)
	}
	afterDelete, err := admin.ListSiteGroups(ctx)
	if err != nil || len(afterDelete) != 0 {
		t.Fatalf("删除后用户组列表应为空: got (%+v, %v)", afterDelete, err)
	}
}

func TestUserStoreIdentityBindingAndEmailUpdate(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	users := NewUserStore(db)

	alice := &model.User{Username: "alice", Email: "alice@example.com", PasswordHash: "h1", DisplayName: "Alice"}
	bob := &model.User{Username: "bob", Email: "bob@example.com", PasswordHash: "", DisplayName: "Bob"}
	if err := users.Create(ctx, alice); err != nil {
		t.Fatalf("创建 alice 失败: %v", err)
	}
	if err := users.Create(ctx, bob); err != nil {
		t.Fatalf("创建 bob 失败: %v", err)
	}

	if err := users.LinkIdentity(ctx, &model.UserIdentity{
		UserID:            alice.ID,
		Provider:          "github",
		ExternalID:        "gh-1",
		ExternalLogin:     "alice-gh",
		ExternalAvatarURL: "https://avatars.example.com/u/1",
	}); err != nil {
		t.Fatalf("绑定身份失败: %v", err)
	}

	ident, err := users.FindIdentityByUser(ctx, alice.ID, "github")
	if err != nil || ident.ExternalID != "gh-1" || ident.ExternalLogin != "alice-gh" || ident.ExternalAvatarURL != "https://avatars.example.com/u/1" {
		t.Fatalf("按用户查询外部身份异常: (%+v, %v)", ident, err)
	}

	if err := users.UpdateIdentity(ctx, alice.ID, "github", "alice-renamed", "https://avatars.example.com/u/1-v2"); err != nil {
		t.Fatalf("刷新外部身份失败: %v", err)
	}
	if err := users.UpdateIdentity(ctx, bob.ID, "github", "missing", "https://avatars.example.com/u/missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("更新不存在的身份期望 ErrNotFound，got %v", err)
	}
	listed, err := users.ListIdentitiesByUserIDs(ctx, []uint64{alice.ID, bob.ID}, "github")
	if err != nil || len(listed) != 1 || listed[0].ExternalLogin != "alice-renamed" || listed[0].ExternalAvatarURL != "https://avatars.example.com/u/1-v2" {
		t.Fatalf("批量按用户查询外部身份异常: (%+v, %v)", listed, err)
	}
	if emptyList, err := users.ListIdentitiesByUserIDs(ctx, nil, "github"); err != nil || len(emptyList) != 0 {
		t.Fatalf("空用户列表批量查询应返回空切片: (%+v, %v)", emptyList, err)
	}

	// 同一用户不可在同一提供商下重复绑定第二个外部账号
	if err := users.LinkIdentity(ctx, &model.UserIdentity{
		UserID:        alice.ID,
		Provider:      "github",
		ExternalID:    "gh-2",
		ExternalLogin: "alice-gh-2",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("同一用户重复绑定同一提供商期望 ErrConflict，got %v", err)
	}

	// 同一外部账号不可绑定给其他本地用户
	if err := users.LinkIdentity(ctx, &model.UserIdentity{
		UserID:        bob.ID,
		Provider:      "github",
		ExternalID:    "gh-1",
		ExternalLogin: "alice-gh",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("跨账号重复绑定外部身份期望 ErrConflict，got %v", err)
	}

	// 验证项目、部件与语言成员列表均能按需回退到 GitHub 头像，且自定义头像优先级更高
	carol := &model.User{
		Username:    "carol",
		Email:       "carol@example.com",
		DisplayName: "Carol",
		AvatarURL:   "https://example.com/carol-custom.png",
	}
	if err := users.Create(ctx, carol); err != nil {
		t.Fatalf("创建 carol 失败: %v", err)
	}
	if err := users.LinkIdentity(ctx, &model.UserIdentity{
		UserID:            carol.ID,
		Provider:          "github",
		ExternalID:        "9002",
		ExternalLogin:     "carol-gh",
		ExternalAvatarURL: "https://avatars.example.com/u/9002",
	}); err != nil {
		t.Fatalf("绑定 carol 身份失败: %v", err)
	}
	// Bob 模拟旧版未写入 ExternalAvatarURL 的绑定记录，应自动回退到 avatars.githubusercontent.com/u/<id>
	if err := users.LinkIdentity(ctx, &model.UserIdentity{
		UserID:        bob.ID,
		Provider:      "github",
		ExternalID:    "9001",
		ExternalLogin: "bob-gh",
	}); err != nil {
		t.Fatalf("绑定 bob 身份失败: %v", err)
	}

	projStore := NewProjectStore(db)
	partStore := NewPartStore(db)
	proj := &model.Project{Slug: "avatar-proj", Name: "Avatar Proj", Namespace: "avatar", ReferenceLanguage: "en_us", CreatedBy: alice.Username}
	if err := projStore.Create(ctx, proj, alice.ID); err != nil {
		t.Fatalf("创建项目失败: %v", err)
	}
	if _, err := projStore.AddMember(ctx, proj.ID, bob.Username, "maintainer"); err != nil {
		t.Fatalf("添加 bob 项目成员失败: %v", err)
	}
	projMembers, err := projStore.AddMember(ctx, proj.ID, carol.Username, "translator")
	if err != nil {
		t.Fatalf("添加 carol 项目成员失败: %v", err)
	}
	avatarByUser := make(map[string]string, len(projMembers))
	for _, m := range projMembers {
		avatarByUser[m.Username] = m.AvatarURL
	}
	if avatarByUser[alice.Username] != "https://avatars.example.com/u/1-v2" ||
		avatarByUser[bob.Username] != "https://avatars.githubusercontent.com/u/9001" ||
		avatarByUser[carol.Username] != "https://example.com/carol-custom.png" {
		t.Fatalf("项目成员头像解析异常: %+v", avatarByUser)
	}

	part := &model.Part{ProjectID: proj.ID, Slug: "core", Name: "Core", Namespace: "core", RepoURL: "https://github.com/example/core"}
	if err := partStore.Create(ctx, part, "en_us"); err != nil {
		t.Fatalf("创建部件失败: %v", err)
	}
	partMembers, err := partStore.AddPartMember(ctx, part.ID, bob.Username, "translator")
	if err != nil || len(partMembers) != 1 || partMembers[0].AvatarURL != "https://avatars.githubusercontent.com/u/9001" {
		t.Fatalf("部件成员 GitHub 头像回退异常: (%+v, %v)", partMembers, err)
	}
	langMembers, err := partStore.AddLanguageMember(ctx, part.ID, "en_us", alice.Username, "proofreader")
	if err != nil || len(langMembers) != 1 || langMembers[0].AvatarURL != "https://avatars.example.com/u/1-v2" {
		t.Fatalf("语言成员 GitHub 头像解析异常: (%+v, %v)", langMembers, err)
	}

	// 邮箱冲突应拒绝更新
	if _, err := users.UpdateEmailAndPassword(ctx, bob.ID, "Alice@Example.com", "h2"); !errors.Is(err, ErrConflict) {
		t.Fatalf("更新为已占用邮箱期望 ErrConflict，got %v", err)
	}

	updatedBob, err := users.UpdateEmailAndPassword(ctx, bob.ID, "bob-new@example.com", "h2")
	if err != nil || updatedBob.Email != "bob-new@example.com" || updatedBob.PasswordHash != "h2" {
		t.Fatalf("更新邮箱与密码异常: (%+v, %v)", updatedBob, err)
	}

	if err := users.UnlinkIdentity(ctx, alice.ID, "github"); err != nil {
		t.Fatalf("解绑身份失败: %v", err)
	}
	if _, err := users.FindIdentityByUser(ctx, alice.ID, "github"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("解绑后应返回 ErrNotFound，got %v", err)
	}
	if err := users.UnlinkIdentity(ctx, alice.ID, "github"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("重复解绑应返回 ErrNotFound，got %v", err)
	}
}

func TestUserDisableArchiveAndCreateWithIdentityAndInvite(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	users := NewUserStore(db)
	admin := NewAdminStore(db)

	owner1 := &model.User{Username: "owner1", Email: "owner1@example.com", PasswordHash: "h1", DisplayName: "Owner One"}
	if err := users.CreateWithInvite(ctx, owner1, "", true); err != nil {
		t.Fatalf("创建首位 owner 失败: %v", err)
	}
	if err := admin.CreateInvite(ctx, &model.InviteCode{Code: "MEM-INV-1", CreatedBy: owner1.ID}); err != nil {
		t.Fatalf("创建邀请码失败: %v", err)
	}
	member := &model.User{Username: "member1", Email: "member1@example.com", PasswordHash: "h2", DisplayName: "Member One"}
	if err := users.CreateWithInvite(ctx, member, "MEM-INV-1", true); err != nil {
		t.Fatalf("创建普通成员失败: %v", err)
	}

	// 仅一名活跃 owner 时，不允许禁用、归档或降级
	if _, err := users.SetDisabled(ctx, "owner1", true); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("禁用唯一活跃 owner 期望 ErrLastOwner，got %v", err)
	}
	if _, err := users.SetArchived(ctx, "owner1", true); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("归档唯一活跃 owner 期望 ErrLastOwner，got %v", err)
	}
	if err := users.UpdateRole(ctx, "owner1", "admin"); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("降级唯一活跃 owner 期望 ErrLastOwner，got %v", err)
	}

	// 将 member1 升级为 owner 后再禁用 member1：由于 member1 不再活跃，owner1 依然受保护
	if err := users.UpdateRole(ctx, "member1", "owner"); err != nil {
		t.Fatalf("提升 member1 为 owner 失败: %v", err)
	}
	disabledMember, err := users.SetDisabled(ctx, "member1", true)
	if err != nil || !disabledMember.Disabled {
		t.Fatalf("禁用第二名 owner 失败: (%+v, %v)", disabledMember, err)
	}
	if _, err := users.SetDisabled(ctx, "owner1", true); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("第二名 owner 已禁用时，owner1 仍不能被禁用，got %v", err)
	}
	if _, err := users.SetArchived(ctx, "owner1", true); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("第二名 owner 已禁用时，owner1 仍不能被归档，got %v", err)
	}

	// 启用 member1 使存在两名活跃 owner 后，即可禁用/归档 owner1
	if _, err := users.SetDisabled(ctx, "member1", false); err != nil {
		t.Fatalf("重新启用 member1 失败: %v", err)
	}
	archivedOwner1, err := users.SetArchived(ctx, "owner1", true)
	if err != nil || archivedOwner1.ArchivedAt == nil {
		t.Fatalf("归档 owner1 失败: (%+v, %v)", archivedOwner1, err)
	}

	// 再创建并禁用一名普通用户，校验 Search 排除禁用/归档用户而 ListAll/Find 保留
	if err := admin.CreateInvite(ctx, &model.InviteCode{Code: "MEM-INV-2", CreatedBy: member.ID}); err != nil {
		t.Fatalf("创建邀请码失败: %v", err)
	}
	regular := &model.User{Username: "regular2", Email: "regular2@example.com", PasswordHash: "h3", DisplayName: "Regular Two"}
	if err := users.CreateWithInvite(ctx, regular, "MEM-INV-2", true); err != nil {
		t.Fatalf("创建普通用户失败: %v", err)
	}
	if _, err := users.SetDisabled(ctx, "regular2", true); err != nil {
		t.Fatalf("禁用普通用户失败: %v", err)
	}

	searchRes, err := users.Search(ctx, "")
	if err != nil {
		t.Fatalf("SearchUsers 失败: %v", err)
	}
	if len(searchRes) != 1 || searchRes[0].Username != "member1" {
		t.Fatalf("Search 应仅返回活跃非归档用户 member1，got %+v", searchRes)
	}
	if u, err := users.FindByUsername(ctx, "owner1"); err != nil || u.ArchivedAt == nil {
		t.Fatalf("FindByUsername 仍应能查询归档用户，got (%+v, %v)", u, err)
	}
	if u, err := users.FindByEmail(ctx, "owner1@example.com"); err != nil || u.ArchivedAt == nil {
		t.Fatalf("FindByEmail 仍应能查询归档用户，got (%+v, %v)", u, err)
	}
	allUsers, err := users.ListAll(ctx)
	if err != nil || len(allUsers) != 3 {
		t.Fatalf("ListAll 应返回全部 3 名用户，got len=%d err=%v", len(allUsers), err)
	}

	// 取消归档 owner1 应清空 ArchivedAt 并重新出现在 Search
	restored, err := users.SetArchived(ctx, "owner1", false)
	if err != nil || restored.ArchivedAt != nil {
		t.Fatalf("取消归档 owner1 失败: (%+v, %v)", restored, err)
	}
	searchAfterRestore, _ := users.Search(ctx, "owner1")
	if len(searchAfterRestore) != 1 || searchAfterRestore[0].Username != "owner1" {
		t.Fatalf("取消归档后 Search 应能搜到 owner1，got %+v", searchAfterRestore)
	}

	// 测试 CreateWithIdentityAndInvite：无效邀请码必须整事务回滚，不能遗留用户或外部身份
	badGH := &model.User{Username: "badgh", Email: "badgh@example.com", DisplayName: "Bad GH"}
	badIdent := &model.UserIdentity{Provider: "github", ExternalID: "gh-bad", ExternalLogin: "badgh"}
	if err := users.CreateWithIdentityAndInvite(ctx, badGH, badIdent, "INVALID-CODE", true); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("无效邀请码期望 ErrInvalidInvite，got %v", err)
	}
	if _, err := users.FindByUsername(ctx, "badgh"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("事务回滚后不应遗留 badgh 用户，got %v", err)
	}
	if _, err := users.FindByIdentity(ctx, "github", "gh-bad"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("事务回滚后不应遗留 gh-bad 外部身份，got %v", err)
	}

	// 有效邀请码应原子提交用户、外部身份并核销邀请码
	if err := admin.CreateInvite(ctx, &model.InviteCode{Code: "GH-INV-1", CreatedBy: member.ID}); err != nil {
		t.Fatalf("创建 GitHub 邀请码失败: %v", err)
	}
	goodGH := &model.User{Username: "goodgh", Email: "goodgh@example.com", DisplayName: "Good GH"}
	goodIdent := &model.UserIdentity{Provider: "github", ExternalID: "gh-good", ExternalLogin: "goodgh"}
	if err := users.CreateWithIdentityAndInvite(ctx, goodGH, goodIdent, "GH-INV-1", true); err != nil {
		t.Fatalf("CreateWithIdentityAndInvite 提交失败: %v", err)
	}
	if _, err := users.FindByIdentity(ctx, "github", "gh-good"); err != nil {
		t.Fatalf("提交后应能查到外部身份，got %v", err)
	}
	// 同一邀请码不可重复使用
	dupGH := &model.User{Username: "dupgh", Email: "dupgh@example.com", DisplayName: "Dup GH"}
	dupIdent := &model.UserIdentity{Provider: "github", ExternalID: "gh-dup", ExternalLogin: "dupgh"}
	if err := users.CreateWithIdentityAndInvite(ctx, dupGH, dupIdent, "GH-INV-1", true); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("已核销邀请码复用期望 ErrInvalidInvite，got %v", err)
	}
}


