package migration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"transcraft/internal/model"
	"transcraft/internal/store"
)

func TestWeblateMigratorProbeMigrateAndRetry(t *testing.T) {
	ctx := context.Background()
	var failSecondOnce atomic.Bool
	failSecondOnce.Store(true)

	weblateServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token secret-wl-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Weblate-Version", "5.8.4")
		switch r.URL.Path {
		case "/api/projects/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 1,
				"results": []map[string]any{
					{"slug": "create", "name": "Create", "web": "https://weblate.example.com/projects/create/", "source_language": "en"},
				},
			})
		case "/api/components/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 2,
				"results": []map[string]any{
					{
						"slug": "core", "name": "Core", "project": "create",
						"repo": "https://github.com/Creators-of-Create/Create", "branch": "mc1.20",
						"filemask": "assets/create/lang/*.json", "template": "assets/create/lang/en_us.json",
						"source_language": "en",
					},
					{
						"slug": "addons", "name": "Addons", "project": "create",
						"repo": "https://github.com/Creators-of-Create/Addons", "branch": "main",
						"filemask": "assets/addons/lang/*.json", "template": "assets/addons/lang/en_us.json",
						"source_language": "en",
					},
				},
			})
		case "/api/users/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 1,
				"results": []map[string]any{
					{"username": "wluser", "full_name": "Weblate Translator", "email": "wl@example.com"},
				},
			})
		case "/api/components/create/core/translations/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"language_code": "en", "total": 1},
					{"language_code": "zh_Hans", "total": 1},
				},
			})
		case "/api/translations/create/core/en/units/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"context": "item.copper", "source": "Copper Ingot", "target": "Copper Ingot", "approved": true},
				},
			})
		case "/api/translations/create/core/zh_Hans/units/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"context": "item.copper", "source": "Copper Ingot", "target": "铜锭", "approved": true,
						"suggestions": []map[string]any{{"user": "wluser", "value": "红铜锭"}},
					},
				},
			})
		case "/api/components/create/addons/translations/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"language_code": "en", "total": 1},
					{"language_code": "zh_Hans", "total": 1},
				},
			})
		case "/api/translations/create/addons/en/units/":
			if failSecondOnce.Swap(false) {
				http.Error(w, "temporary failure", http.StatusBadGateway)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"context": "item.gear", "source": "Gear", "target": "Gear", "approved": true},
				},
			})
		case "/api/translations/create/addons/zh_Hans/units/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"context": "item.gear", "source": "Gear", "target": "齿轮", "approved": false},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer weblateServer.Close()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开测试 SQLite 失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	users := store.NewUserStore(db)
	projects := store.NewProjectStore(db)
	parts := store.NewPartStore(db)
	trans := store.NewTranslationStore(db)
	tasks := store.NewMigrationTaskStore(db)

	adminUser := &model.User{Username: "admin", Email: "admin@example.com", PasswordHash: "h", DisplayName: "Admin"}
	_ = users.Create(ctx, adminUser)

	migrator := NewMigrator(NewHTTPWeblateClient(), users, projects, parts, trans, tasks)

	// 1. 探测实例
	probe, err := migrator.Probe(ctx, weblateServer.URL, "secret-wl-token")
	if err != nil || probe.Version != "5.8.4" || len(probe.Projects) != 1 || len(probe.Projects[0].Components) != 2 {
		t.Fatalf("探测 Weblate 异常: (%+v, %v)", probe, err)
	}

	// 2. 启动异步迁移：core 成功，addons 首次触发 502 失败
	task, err := migrator.Start(ctx, adminUser, StartInput{
		BaseURL:                   weblateServer.URL,
		APIToken:                  "secret-wl-token",
		Components:                []string{"create/core", "create/addons"},
		IncludeApproved:           true,
		IncludeSuggestions:        true,
		IncludeUsers:              true,
		PreferWeblateTranslations: true,
		ConflictPolicy:            "skip",
	})
	if err != nil {
		t.Fatalf("启动迁移失败: %v", err)
	}
	migrator.Wait()

	afterFirst, err := migrator.GetByID(ctx, task.ID)
	if err != nil || afterFirst.Status != "completed_with_errors" || afterFirst.ImportedParts != 1 || afterFirst.ImportedUsers != 1 {
		t.Fatalf("首次迁移完成状态异常: (%+v, %v)", afterFirst, err)
	}

	// 3. 重试失败项 addons -> 全部完成
	if _, err := migrator.Retry(ctx, adminUser, task.ID, "secret-wl-token"); err != nil {
		t.Fatalf("重试迁移失败: %v", err)
	}
	migrator.Wait()

	afterRetry, err := migrator.Latest(ctx)
	if err != nil || afterRetry == nil || afterRetry.Status != "completed" || afterRetry.CompletedItems != 2 || afterRetry.ImportedParts != 2 {
		t.Fatalf("重试后状态异常: (%+v, %v)", afterRetry, err)
	}
	if len(afterRetry.Items) != 2 || afterRetry.Items[1].Status != "done" || afterRetry.Items[1].ImportedStrings != 2 {
		t.Fatalf("重试后 addons 明细未进入 done 状态或未导入译文: %+v", afterRetry.Items)
	}
	addonsPart, pErr := parts.FindBySlugs(ctx, "create", "addons")
	if pErr != nil {
		t.Fatalf("查询重试导入的 addons 部件失败: %v", pErr)
	}
	zhRows, tErr := trans.ListTranslations(ctx, addonsPart.ID, "zh_cn")
	if tErr != nil || len(zhRows) != 1 || zhRows[0].TargetText != "齿轮" {
		t.Fatalf("重试后 addons 中文译文未落库: (%+v, %v)", zhRows, tErr)
	}
}
