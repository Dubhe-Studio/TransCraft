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
