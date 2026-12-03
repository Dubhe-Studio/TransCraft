package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/glebarez/sqlite"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"transcraft/internal/access"
	"transcraft/internal/auth"
	"transcraft/internal/model"
	"transcraft/internal/secret"
	"transcraft/internal/store"
)

func setupPhase2Server(t *testing.T) (*server.Hertz, *auth.Authenticator, *testCodeCapture) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("表迁移失败: %v", err)
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	cipher, err := secret.NewAESGCMCipher("http-phase2-test-key")
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	projects := store.NewProjectStore(db)
	parts := store.NewPartStore(db)
	checker := access.NewChecker(projects, parts)
	sessions := auth.NewRedisSessionStore(rdb)
	capture := &testCodeCapture{}
	authenticator := auth.NewAuthenticator(users, admin, sessions, capture, cipher, auth.NewGitHubClient("", ""), time.Hour)

	srv := NewServer("127.0.0.1:0", &Deps{
		Users:     users,
		Admin:     admin,
		Projects:  projects,
		Parts:     parts,
		Access:    checker,
		Auth:      authenticator,
		PublicURL: "http://127.0.0.1:8080",
	})
	return srv, authenticator, capture
}

func registerTestUser(t *testing.T, authenticator *auth.Authenticator, capture *testCodeCapture, username, email string) auth.LoginResult {
	t.Helper()
	ctx := context.Background()
	if err := authenticator.SendEmailCode(ctx, email); err != nil {
		t.Fatalf("发送验证码失败: %v", err)
	}
	res, err := authenticator.Register(ctx, auth.RegisterInput{
		Username:  username,
		Email:     email,
		Password:  "pass1234",
		EmailCode: capture.code,
	})
	if err != nil {
		t.Fatalf("注册用户 %s 失败: %v", username, err)
	}
	return *res
}

func TestPhase2ProjectsPartsGroupsAndFourLevelPermissions(t *testing.T) {
	srv, authenticator, capture := setupPhase2Server(t)

	_ = registerTestUser(t, authenticator, capture, "siteowner", "site@example.com")
	creator := registerTestUser(t, authenticator, capture, "alice", "alice@example.com")
	translator := registerTestUser(t, authenticator, capture, "bob", "bob@example.com")
	proof := registerTestUser(t, authenticator, capture, "carol", "carol@example.com")

	// 1. 非法 slug 拒绝，合法项目创建
	status, _ := doJSONRequest(t, srv, "POST", "/api/projects", creator.Token, map[string]any{
		"slug":              "Bad_Slug",
		"name":              "Create",
		"namespace":         "create",
		"referenceLanguage": "en_us",
	})
	if status != consts.StatusBadRequest {
		t.Fatalf("非法 slug 应返回 400，got %d", status)
	}

	status, projBody := doJSONRequest(t, srv, "POST", "/api/projects", creator.Token, map[string]any{
		"slug":              "create-mod",
		"name":              "Create",
		"namespace":         "create",
		"description":       "机械动力模组汉化",
		"fileMask":          "assets/create/lang/*.json",
		"templatePath":      "assets/create/lang/en_us.json",
		"referenceLanguage": "en_us",
	})
	if status != consts.StatusOK {
		t.Fatalf("创建项目失败: status=%d body=%s", status, projBody)
	}
	var proj projectDetailView
	if err := json.Unmarshal(projBody, &proj); err != nil {
		t.Fatalf("解析项目响应失败: %v", err)
	}
	if !proj.Followed || !proj.CanManage || proj.Role != "owner" {
		t.Fatalf("创建者项目视图字段异常: %+v", proj)
	}

	// slug 重复应返回 409
	status, _ = doJSONRequest(t, srv, "POST", "/api/projects", translator.Token, map[string]any{
		"slug":      "create-mod",
		"name":      "Dup",
		"namespace": "dup",
	})
	if status != consts.StatusConflict {
		t.Fatalf("重复 slug 应返回 409，got %d", status)
	}

	// 支持按数字 ID 与 slug 双寻址
	status, bySlugBody := doJSONRequest(t, srv, "GET", "/api/projects/create-mod", translator.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(bySlugBody, []byte(`"canManage":false`)) {
		t.Fatalf("普通用户按 slug 查询项目异常: status=%d body=%s", status, bySlugBody)
	}

	// 关注与用户主页联动
	status, _ = doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/projects/%d/follow", proj.ID), translator.Token, nil)
	if status != consts.StatusNoContent {
		t.Fatalf("关注项目失败: %d", status)
	}
	status, profileBody := doJSONRequest(t, srv, "GET", "/api/users/bob", creator.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(profileBody, []byte(`"create-mod"`)) {
		t.Fatalf("公开主页未包含关注项目: status=%d body=%s", status, profileBody)
	}

	// 2. 创建部件、语言增删、禁止删除参考语言
	status, partBody := doJSONRequest(t, srv, "POST", "/api/parts", creator.Token, map[string]any{
		"projectId":    proj.ID,
		"slug":         "main",
		"name":         "主模块",
		"namespace":    "create",
		"repoUrl":      "https://github.com/example/create",
		"branch":       "mc1.20",
		"forkOwner":    "transcraft-bot",
		"forkBranch":   "l10n-main",
		"fileMask":     "",
		"templatePath": "",
	})
	if status != consts.StatusOK {
		t.Fatalf("创建部件失败: status=%d body=%s", status, partBody)
	}
	var part partView
	if err := json.Unmarshal(partBody, &part); err != nil {
		t.Fatalf("解析部件响应失败: %v", err)
	}

	// 禁止删除项目参考语言 en_us
	status, _ = doJSONRequest(t, srv, "DELETE", fmt.Sprintf("/api/parts/%d/languages/en_us", part.ID), creator.Token, nil)
	if status != consts.StatusBadRequest {
		t.Fatalf("删除参考语言应返回 400，got %d", status)
	}
	status, langBody := doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/languages", part.ID), creator.Token, map[string]string{"code": "zh_cn"})
	if status != consts.StatusOK || !bytes.Contains(langBody, []byte(`"zh_cn"`)) {
		t.Fatalf("添加部件语言失败: status=%d body=%s", status, langBody)
	}

	// 3. 四级权限验证：给 carol 授予 zh_cn 校对权限，给 bob 加入无 approve 权限的用户组
	status, _ = doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/languages/zh_cn/members", part.ID), creator.Token, map[string]string{
		"username": "carol",
		"role":     "proofreader",
	})
	if status != consts.StatusOK {
		t.Fatalf("添加语言校对失败: %d", status)
	}

	// carol 在 zh_cn 下 canApprove=true, canManage=false；在 en_us 下 canApprove=false
	status, zhDetail := doJSONRequest(t, srv, "GET", "/api/projects/create-mod/parts/main?lang=zh_cn", proof.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(zhDetail, []byte(`"canApprove":true`)) || !bytes.Contains(zhDetail, []byte(`"canManage":false`)) {
		t.Fatalf("carol 在 zh_cn 权限标记异常: status=%d body=%s", status, zhDetail)
	}
	status, enDetail := doJSONRequest(t, srv, "GET", "/api/projects/create-mod/parts/main?lang=en_us", proof.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(enDetail, []byte(`"canApprove":false`)) {
		t.Fatalf("carol 在 en_us 权限标记异常: status=%d body=%s", status, enDetail)
	}

	// 将 bob 加入含 approve 权限的项目用户组后，任意语言均应具备批准权
	status, grpBody := doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/projects/%d/groups", proj.ID), creator.Token, map[string]any{
		"name":        "审校组",
		"permissions": []string{"approve"},
		"members":     []string{"bob"},
	})
	if status != consts.StatusOK || !bytes.Contains(grpBody, []byte(`"审校组"`)) {
		t.Fatalf("创建项目用户组失败: status=%d body=%s", status, grpBody)
	}
	status, bobDetail := doJSONRequest(t, srv, "GET", fmt.Sprintf("/api/parts/%d?lang=en_us", part.ID), translator.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(bobDetail, []byte(`"canApprove":true`)) {
		t.Fatalf("用户组授予 approve 后 bob 应有批准权: status=%d body=%s", status, bobDetail)
	}

	// 普通成员尝试删除项目应返回 403
	status, _ = doJSONRequest(t, srv, "DELETE", fmt.Sprintf("/api/projects/%d", proj.ID), translator.Token, nil)
	if status != consts.StatusForbidden {
		t.Fatalf("无权用户删除项目应返回 403，got %d", status)
	}

	// 级联删除项目成功
	status, _ = doJSONRequest(t, srv, "DELETE", fmt.Sprintf("/api/projects/%d", proj.ID), creator.Token, nil)
	if status != consts.StatusNoContent {
		t.Fatalf("删除项目失败: %d", status)
	}
	status, _ = doJSONRequest(t, srv, "GET", "/api/projects/create-mod", creator.Token, nil)
	if status != consts.StatusNotFound {
		t.Fatalf("删除后查询项目应返回 404，got %d", status)
	}
	// 确认 ut 包导入已被使用（静默避免 unused）
	_ = ut.PerformRequest
}
