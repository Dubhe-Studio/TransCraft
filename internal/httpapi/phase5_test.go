package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	"transcraft/internal/migration"
	"transcraft/internal/model"
	"transcraft/internal/secret"
	"transcraft/internal/store"
)

func setupPhase5Server(t *testing.T, weblateURL string) (*server.Hertz, *auth.Authenticator, *testCodeCapture, *migration.Migrator) {
	t.Helper()
	_ = weblateURL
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

	cipher, err := secret.NewAESGCMCipher("http-phase5-test-key")
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	projects := store.NewProjectStore(db)
	parts := store.NewPartStore(db)
	trans := store.NewTranslationStore(db)
	tasks := store.NewMigrationTaskStore(db)
	checker := access.NewChecker(projects, parts)
	migrator := migration.NewMigrator(migration.NewHTTPWeblateClient(), users, projects, parts, trans, tasks)
	sessions := auth.NewRedisSessionStore(rdb)
	capture := &testCodeCapture{}
	authenticator := auth.NewAuthenticator(users, admin, sessions, capture, cipher, auth.NewGitHubClient("", ""), time.Hour)

	srv := NewServer("127.0.0.1:0", &Deps{
		Users:      users,
		Admin:      admin,
		Projects:   projects,
		Parts:      parts,
		Migrations: migrator,
		Access:     checker,
		Auth:       authenticator,
		PublicURL:  "http://127.0.0.1:8080",
	})
	return srv, authenticator, capture, migrator
}

func TestPhase5WeblateMigrationHTTP(t *testing.T) {
	wlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/projects/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count":   1,
				"results": []map[string]any{{"slug": "mod", "name": "Mod", "source_language": "en"}},
			})
		case "/api/components/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 1,
				"results": []map[string]any{{
					"slug": "core", "name": "Core", "project": "mod",
					"repo": "https://github.com/example/mod", "branch": "main",
					"filemask": "assets/mod/lang/*.json", "template": "assets/mod/lang/en_us.json",
					"source_language": "en",
				}},
			})
		case "/api/users/":
			_ = json.NewEncoder(w).Encode(map[string]any{"count": 0, "results": []any{}})
		case "/api/components/mod/core/translations/":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"language_code": "en", "total": 1}}})
		case "/api/translations/mod/core/en/units/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{"context": "k1", "source": "Key 1", "target": "Key 1", "approved": true}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer wlServer.Close()

	srv, authenticator, capture, migrator := setupPhase5Server(t, wlServer.URL)
	owner := registerTestUser(t, authenticator, capture, "wladmin", "wla@example.com")
	member := registerTestUser(t, authenticator, capture, "wluser", "wlu@example.com")

	// 非管理员拒绝访问探测与迁移接口
	status, _ := doJSONRequest(t, srv, "GET", "/api/admin/migrations/weblate/latest", member.Token, nil)
	if status != consts.StatusForbidden {
		t.Fatalf("非管理员访问迁移接口应返回 403，got %d", status)
	}

	// 探测接口与启动迁移
	status, probeBody := doJSONRequest(t, srv, "POST", "/api/admin/migrations/weblate/probe", owner.Token, map[string]string{
		"baseUrl":  wlServer.URL,
		"apiToken": "tok-1",
	})
	if status != consts.StatusOK || !bytes.Contains(probeBody, []byte(`"mod"`)) {
		t.Fatalf("探测接口返回异常: status=%d body=%s", status, probeBody)
	}

	status, startBody := doJSONRequest(t, srv, "POST", "/api/admin/migrations/weblate", owner.Token, migration.StartInput{
		BaseURL:        wlServer.URL,
		APIToken:       "tok-1",
		Components:     []string{"mod/core"},
		ConflictPolicy: "skip",
	})
	if status != consts.StatusOK {
		t.Fatalf("启动迁移失败: status=%d body=%s", status, startBody)
	}
	var started migration.TaskView
	if err := json.Unmarshal(startBody, &started); err != nil {
		t.Fatalf("解析任务响应失败: %v", err)
	}
	migrator.Wait()

	status, detailBody := doJSONRequest(t, srv, "GET", "/api/admin/migrations/weblate/"+started.ID, owner.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(detailBody, []byte(`"completed"`)) {
		t.Fatalf("查询迁移详情失败: status=%d body=%s", status, detailBody)
	}
}
