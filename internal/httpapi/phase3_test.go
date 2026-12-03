package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/glebarez/sqlite"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"transcraft/internal/access"
	"transcraft/internal/auth"
	"transcraft/internal/model"
	"transcraft/internal/secret"
	"transcraft/internal/store"
	"transcraft/internal/translation"
)

func setupPhase3Server(t *testing.T) (*server.Hertz, *auth.Authenticator, *testCodeCapture) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	cipher, err := secret.NewAESGCMCipher("http-phase3-test-key")
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	projects := store.NewProjectStore(db)
	parts := store.NewPartStore(db)
	trans := store.NewTranslationStore(db)
	checker := access.NewChecker(projects, parts)
	engine := translation.NewEngine(projects, parts, trans, checker)
	sessions := auth.NewRedisSessionStore(rdb)
	capture := &testCodeCapture{}
	authenticator := auth.NewAuthenticator(users, admin, sessions, capture, cipher, auth.NewGitHubClient("", ""), time.Hour)

	srv := NewServer("127.0.0.1:0", &Deps{
		Users:     users,
		Admin:     admin,
		Projects:  projects,
		Parts:     parts,
		Trans:     engine,
		Access:    checker,
		Auth:      authenticator,
		PublicURL: "http://127.0.0.1:8080",
	})
	return srv, authenticator, capture
}

func TestPhase3TranslationSuggestionsImportAndProgress(t *testing.T) {
	srv, authenticator, capture := setupPhase3Server(t)

	_ = registerTestUser(t, authenticator, capture, "siteadmin", "sa@example.com")
	owner := registerTestUser(t, authenticator, capture, "projowner", "po@example.com")
	worker := registerTestUser(t, authenticator, capture, "worker", "wk@example.com")

	_, projRaw := doJSONRequest(t, srv, "POST", "/api/projects", owner.Token, map[string]any{
		"slug":              "botania",
		"name":              "Botania",
		"namespace":         "botania",
		"referenceLanguage": "en_us",
	})
	var proj projectDetailView
	if err := json.Unmarshal(projRaw, &proj); err != nil {
		t.Fatalf("解析项目失败: %v", err)
	}

	_, partRaw := doJSONRequest(t, srv, "POST", "/api/parts", owner.Token, map[string]any{
		"projectId": proj.ID,
		"slug":      "main",
		"name":      "Main",
		"namespace": "botania",
		"repoUrl":   "https://github.com/example/botania",
		"branch":    "main",
	})
	var part partView
	if err := json.Unmarshal(partRaw, &part); err != nil {
		t.Fatalf("解析部件失败: %v", err)
	}

	// 导入英文模板初始化词条
	status, impRaw := doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/entries/import?lang=en_us", part.ID), owner.Token, map[string]any{
		"entries": map[string]string{
			"item.petal": "Mystical Petal",
			"item.wand":  "Wand of the Forest %s",
		},
		"overwrite": false,
	})
	if status != consts.StatusOK || !bytes.Contains(impRaw, []byte(`"imported":2`)) {
		t.Fatalf("导入参考语言失败: status=%d body=%s", status, impRaw)
	}

	// 维护者为部件开启 zh_cn 语言
	status, _ = doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/languages", part.ID), owner.Token, map[string]string{"code": "zh_cn"})
	if status != consts.StatusOK {
		t.Fatalf("添加部件语言失败: %d", status)
	}

	// 译者保存 item.petal，并提交 item.wand 的建议
	status, _ = doJSONRequest(t, srv, "PUT", fmt.Sprintf("/api/parts/%d/entries/item.petal?lang=zh_cn", part.ID), worker.Token, map[string]string{
		"text": "神秘花瓣",
	})
	if status != consts.StatusNoContent {
		t.Fatalf("保存译文失败: %d", status)
	}

	// 普通译者无权覆盖导入和直接批准
	status, _ = doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/entries/import?lang=zh_cn", part.ID), worker.Token, map[string]any{
		"entries":   map[string]string{"item.petal": "新译文"},
		"overwrite": true,
	})
	if status != consts.StatusForbidden {
		t.Fatalf("普通译者覆盖导入应返回 403，got %d", status)
	}
	status, _ = doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/entries/item.petal/approve?lang=zh_cn", part.ID), worker.Token, nil)
	if status != consts.StatusForbidden {
		t.Fatalf("普通译者批准条目应返回 403，got %d", status)
	}

	// 建议流程：提交 -> 所有者采纳
	status, suggRaw := doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/entries/item.wand/suggestions?lang=zh_cn", part.ID), worker.Token, map[string]string{
		"text": "森林法杖 %s",
	})
	if status != consts.StatusOK {
		t.Fatalf("提交建议失败: status=%d body=%s", status, suggRaw)
	}
	var sugg translation.SuggestionView
	if err := json.Unmarshal(suggRaw, &sugg); err != nil {
		t.Fatalf("解析建议失败: %v", err)
	}
	status, _ = doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/entries/item.wand/suggestions/%d/accept?lang=zh_cn", part.ID, sugg.ID), owner.Token, nil)
	if status != consts.StatusNoContent {
		t.Fatalf("采纳建议失败: %d", status)
	}

	// 验证工作台词条列表与进度统计
	status, listRaw := doJSONRequest(t, srv, "GET", fmt.Sprintf("/api/parts/%d/entries?lang=zh_cn", part.ID), owner.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(listRaw, []byte(`"森林法杖 %s"`)) {
		t.Fatalf("查询词条列表异常: status=%d body=%s", status, listRaw)
	}
	status, progRaw := doJSONRequest(t, srv, "GET", "/api/projects/followed/progress?lang=zh_cn", owner.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(progRaw, []byte(`"translatedPercent":100`)) {
		t.Fatalf("关注项目进度统计异常: status=%d body=%s", status, progRaw)
	}
}
