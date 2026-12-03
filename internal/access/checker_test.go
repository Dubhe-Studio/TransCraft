package access

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"transcraft/internal/model"
	"transcraft/internal/store"
)

func TestFourLevelAccessHierarchy(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开测试 SQLite 失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("自动迁移失败: %v", err)
	}

	users := store.NewUserStore(db)
	projects := store.NewProjectStore(db)
	parts := store.NewPartStore(db)
	checker := NewChecker(projects, parts)

	siteOwner := &model.User{Username: "siteowner", Email: "so@example.com", PasswordHash: "h", DisplayName: "SiteOwner"}
	projMaint := &model.User{Username: "projmaint", Email: "pm@example.com", PasswordHash: "h", DisplayName: "ProjMaint"}
	partMaint := &model.User{Username: "partmaint", Email: "partm@example.com", PasswordHash: "h", DisplayName: "PartMaint"}
	groupApprover := &model.User{Username: "grpapp", Email: "ga@example.com", PasswordHash: "h", DisplayName: "GrpApprover"}
	zhProofreader := &model.User{Username: "zhproof", Email: "zp@example.com", PasswordHash: "h", DisplayName: "ZhProof"}
	translator := &model.User{Username: "plain", Email: "pl@example.com", PasswordHash: "h", DisplayName: "Plain"}

	for _, u := range []*model.User{siteOwner, projMaint, partMaint, groupApprover, zhProofreader, translator} {
		if err := users.Create(ctx, u); err != nil {
			t.Fatalf("创建测试用户 %s 失败: %v", u.Username, err)
		}
	}

	project := &model.Project{
		Slug:              "create",
		Name:              "Create",
		Namespace:         "create",
		ReferenceLanguage: "en_us",
		CreatedBy:         projMaint.Username,
	}
	if err := projects.Create(ctx, project, projMaint.ID); err != nil {
		t.Fatalf("创建项目失败: %v", err)
	}
	if _, err := projects.CreateGroup(ctx, project.ID, "校对组", []string{"approve"}, []string{groupApprover.Username}); err != nil {
		t.Fatalf("创建项目用户组失败: %v", err)
	}

	part := &model.Part{
		ProjectID: project.ID,
		Slug:      "core",
		Name:      "Core",
		Namespace: "create",
	}
	if err := parts.Create(ctx, part, project.ReferenceLanguage); err != nil {
		t.Fatalf("创建部件失败: %v", err)
	}
	if _, err := parts.AddPartMember(ctx, part.ID, partMaint.Username, "maintainer"); err != nil {
		t.Fatalf("添加部件维护者失败: %v", err)
	}
	if _, err := parts.AddLanguageMember(ctx, part.ID, "zh_cn", zhProofreader.Username, "proofreader"); err != nil {
		t.Fatalf("添加语言校对失败: %v", err)
	}

	assertBool := func(name string, got, want bool) {
		t.Helper()
		if got != want {
			t.Fatalf("%s: got %v, want %v", name, got, want)
		}
	}

	// 站点所有者拥有全量权限
	ok, _ := checker.CanManageProject(ctx, siteOwner, project.ID)
	assertBool("siteOwner CanManageProject", ok, true)
	ok, _ = checker.CanApprove(ctx, siteOwner, part, "ja_jp")
	assertBool("siteOwner CanApprove", ok, true)

	// 部件维护者可管理部件但不可管理项目
	ok, _ = checker.CanManageProject(ctx, partMaint, project.ID)
	assertBool("partMaint CanManageProject", ok, false)
	ok, _ = checker.CanManagePart(ctx, partMaint, part)
	assertBool("partMaint CanManagePart", ok, true)
	ok, _ = checker.CanApprove(ctx, partMaint, part, "ja_jp")
	assertBool("partMaint CanApprove", ok, true)

	// 项目用户组含 approve 权限时可批准，但不可管理部件
	ok, _ = checker.CanManagePart(ctx, groupApprover, part)
	assertBool("groupApprover CanManagePart", ok, false)
	ok, _ = checker.CanApprove(ctx, groupApprover, part, "zh_cn")
	assertBool("groupApprover CanApprove", ok, true)

	// 语言级校对仅对该语言拥有批准权
	ok, _ = checker.CanApprove(ctx, zhProofreader, part, "zh_cn")
	assertBool("zhProofreader CanApprove zh_cn", ok, true)
	ok, _ = checker.CanApprove(ctx, zhProofreader, part, "ja_jp")
	assertBool("zhProofreader CanApprove ja_jp", ok, false)

	// 普通译者既无管理权也无批准权
	ok, _ = checker.CanApprove(ctx, translator, part, "zh_cn")
	assertBool("translator CanApprove zh_cn", ok, false)
}
