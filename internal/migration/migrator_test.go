package migration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestWeblateMigratorRealAPIContracts(t *testing.T) {
	ctx := context.Background()
	var baseURL string
	var sawDoubleEncodedCategory atomic.Bool

	weblateServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Weblate-Version", "2026.11.2")

		// 确认分类嵌套路径在发往 Weblate 时仍保留 %252F 双重转义（stdlib url.Parse 在 EscapedPath 一致时会省略 RawPath，因此直接校验 wire 级 RequestURI）
		if strings.HasPrefix(r.RequestURI, "/api/components/anvilcraft/docs%252Fusage/translations/") ||
			strings.HasPrefix(r.RequestURI, "/api/translations/anvilcraft/docs%252Fusage/en_US/units/") {
			sawDoubleEncodedCategory.Store(true)
		}

		// 若客户端错误使用仓库语言码（en_us / zh_cn）请求 Weblate units 接口，模拟 Weblate 返回 404
		reqPath := r.URL.EscapedPath()
		switch reqPath {
		case "/api/projects/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 1,
				"results": []map[string]any{
					{
						"slug":            "anvilcraft",
						"name":            "Anvil-Dev/AnvilCraft",
						"web":             baseURL + "/projects/anvilcraft/",
						"source_language": map[string]any{"code": "en_US"},
					},
				},
			})
		case "/api/components/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 3,
				"results": []map[string]any{
					{
						"slug":             "1-21-1-6",
						"name":             "1.21/1.6",
						"url":              baseURL + "/api/components/anvilcraft/1-21-1-6/",
						"translations_url": baseURL + "/api/components/anvilcraft/1-21-1-6/translations/",
						"is_glossary":      false,
						"project":          baseURL + "/api/projects/anvilcraft/",
						"repo":             "https://github.com/Anvil-Dev/AnvilCraft",
						"branch":           "1.21",
						"filemask":         "src/main/resources/assets/anvilcraft/lang/*.json",
						"template":         "src/main/resources/assets/anvilcraft/lang/en_us.json",
						"source_language":  map[string]any{"code": "en_US"},
					},
					{
						"slug":             "usage",
						"name":             "Docs Usage",
						"url":              baseURL + "/api/components/anvilcraft/docs%252Fusage/",
						"translations_url": baseURL + "/api/components/anvilcraft/docs%252Fusage/translations/",
						"is_glossary":      false,
						"project":          baseURL + "/api/projects/anvilcraft/",
						"repo":             "https://github.com/Anvil-Dev/AnvilCraft",
						"branch":           "main",
						"filemask":         "docs/*.json",
						"template":         "docs/en_us.json",
						"source_language":  map[string]any{"code": "en_US"},
					},
					{
						"slug":             "glossary",
						"name":             "Anvil-Dev/AnvilCraft",
						"url":              baseURL + "/api/components/anvilcraft/glossary/",
						"translations_url": baseURL + "/api/components/anvilcraft/glossary/translations/",
						"is_glossary":      true,
						"project":          baseURL + "/api/projects/anvilcraft/",
						"filemask":         "glossary/*.tbx",
						"source_language":  map[string]any{"code": "en_US"},
					},
				},
			})
		case "/api/users/":
			_ = json.NewEncoder(w).Encode(map[string]any{"count": 0, "results": []any{}})
		case "/api/components/anvilcraft/1-21-1-6/translations/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"language_code":  "en_us",
						"language":       map[string]any{"code": "en_US"},
						"units_list_url": baseURL + "/api/translations/anvilcraft/1-21-1-6/en_US/units/",
						"total":          1,
					},
					{
						"language_code":  "zh_cn",
						"language":       map[string]any{"code": "zh_Hans"},
						"units_list_url": baseURL + "/api/translations/anvilcraft/1-21-1-6/zh_Hans/units/",
						"total":          1,
					},
					{
						"language_code":  "zh_meme",
						"language":       map[string]any{"code": "zh_MEME"},
						"units_list_url": baseURL + "/api/translations/anvilcraft/1-21-1-6/zh_MEME/units/",
						"total":          1,
					},
				},
			})
		case "/api/components/anvilcraft/docs%252Fusage/translations/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"language_code":  "en_us",
						"language":       map[string]any{"code": "en_US"},
						"units_list_url": baseURL + "/api/translations/anvilcraft/docs%252Fusage/en_US/units/",
						"total":          1,
					},
				},
			})
		case "/api/translations/anvilcraft/1-21-1-6/en_US/units/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": 101, "context": "item.anvilcraft.anvil", "source": []string{"Anvil"}, "target": []string{"Anvil"}, "approved": true},
				},
			})
		case "/api/translations/anvilcraft/1-21-1-6/zh_Hans/units/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"id":             102,
						"context":        "item.anvilcraft.anvil",
						"source":         []string{"Anvil"},
						"target":         []string{"铁砧"},
						"approved":       true,
						"has_suggestion": true,
					},
				},
			})
		case "/api/translations/anvilcraft/docs%252Fusage/en_US/units/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": 201, "context": "doc.intro", "source": []string{"Intro"}, "target": []string{"Intro"}, "approved": true},
				},
			})
		case "/api/suggestions/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"unit":      baseURL + "/api/units/102/",
						"target":    []string{"超级铁砧"},
						"user":      baseURL + "/api/users/alice/",
						"timestamp": "2026-12-01T10:00:00Z",
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"type":   "client_error",
				"errors": []map[string]any{{"code": "not_found", "detail": "Not found.", "attr": nil}},
			})
		}
	}))
	defer weblateServer.Close()
	baseURL = weblateServer.URL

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

	probe, err := migrator.Probe(ctx, weblateServer.URL, "tok")
	if err != nil {
		t.Fatalf("探测失败: %v", err)
	}
	if len(probe.Projects) != 1 || len(probe.Projects[0].Components) != 2 {
		t.Fatalf("探测结果应过滤 glossary 并保留 2 个部件，got %+v", probe.Projects)
	}
	if probe.Projects[0].Components[0].Slug != "1-21-1-6" || probe.Projects[0].Components[1].Slug != "docs/usage" {
		t.Fatalf("部件路径提取异常: %+v", probe.Projects[0].Components)
	}

	task, err := migrator.Start(ctx, adminUser, StartInput{
		BaseURL:                   weblateServer.URL,
		APIToken:                  "tok",
		Components:                []string{"anvilcraft/1-21-1-6", "anvilcraft/docs/usage"},
		IncludeApproved:           true,
		IncludeSuggestions:        true,
		PreferWeblateTranslations: true,
		ConflictPolicy:            "skip",
	})
	if err != nil {
		t.Fatalf("启动迁移失败: %v", err)
	}
	migrator.Wait()

	doneTask, err := migrator.GetByID(ctx, task.ID)
	if err != nil {
		t.Fatalf("读取迁移任务失败: %v", err)
	}
	if doneTask.Status != "completed" || doneTask.ImportedParts != 2 || doneTask.ImportedStrings != 3 || doneTask.ImportedSuggestions != 1 {
		t.Fatalf("迁移结果异常: %+v", doneTask)
	}
	if !sawDoubleEncodedCategory.Load() {
		t.Fatal("请求分类嵌套部件时未保留 %%252F 编码")
	}

	mainPart, err := parts.FindBySlugs(ctx, "anvilcraft", "1-21-1-6")
	if err != nil {
		t.Fatalf("查询导入部件失败: %v", err)
	}
	enRows, err := trans.ListTranslations(ctx, mainPart.ID, "en_us")
	if err != nil || len(enRows) != 1 || enRows[0].Dirty {
		t.Fatalf("参考语言 en_us 迁移后不应被标记为 dirty: (%+v, %v)", enRows, err)
	}
	zhRows, err := trans.ListTranslations(ctx, mainPart.ID, "zh_cn")
	if err != nil || len(zhRows) != 1 || zhRows[0].TargetText != "铁砧" || !zhRows[0].Dirty {
		t.Fatalf("中文译文未正确落库或未按 PreferWeblateTranslations 标脏: (%+v, %v)", zhRows, err)
	}
	suggs, err := trans.ListSuggestions(ctx, mainPart.ID, "zh_cn", "item.anvilcraft.anvil")
	if err != nil || len(suggs) != 1 || suggs[0].Username != "alice" || suggs[0].Text != "超级铁砧" {
		t.Fatalf("Weblate 全局建议未正确导入: (%+v, %v)", suggs, err)
	}
}

func TestWeblateClientPaginationAndOriginCheck(t *testing.T) {
	ctx := context.Background()
	var baseURL string
	var evilURL string
	var evilHit atomic.Bool
	evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHit.Store(true)
		http.Error(w, "should not be contacted", http.StatusTeapot)
	}))
	defer evilSrv.Close()
	evilURL = evilSrv.URL

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.EscapedPath() {
		case "/api/components/":
			if r.URL.Query().Get("page") == "2" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"next": nil,
					"results": []map[string]any{
						{"slug": "comp-2", "name": "Comp 2", "project": baseURL + "/api/projects/p1/"},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"next": baseURL + "/api/components/?page=2",
				"results": []map[string]any{
					{"slug": "comp-1", "name": "Comp 1", "project": baseURL + "/api/projects/p1/"},
				},
			})
		case "/api/projects/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"next": evilURL + "/api/projects/?page=2",
				"results": []map[string]any{
					{"slug": "p1", "name": "P1"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	baseURL = srv.URL

	client := NewHTTPWeblateClient()
	comps, err := client.ListComponents(ctx, baseURL, "tok")
	if err != nil || len(comps) != 2 || comps[0].Slug != "comp-1" || comps[1].Slug != "comp-2" {
		t.Fatalf("分页拉取 Weblate 部件失败: (%+v, %v)", comps, err)
	}
	projs, err := client.ListProjects(ctx, baseURL, "tok")
	if err != nil || len(projs) != 1 || projs[0].Slug != "p1" {
		t.Fatalf("遇到跨源 next 分页链接时应安全截断并返回首页项目，got (%+v, %v)", projs, err)
	}
	if evilHit.Load() {
		t.Fatal("不应向跨源 next 分页地址发起请求")
	}
}

func TestWeblateMigratorSuggestionWarningRetryAndOverwrite(t *testing.T) {
	ctx := context.Background()
	var baseURL string
	var failCategoryOnce atomic.Bool
	var zhTarget atomic.Value
	failCategoryOnce.Store(true)
	zhTarget.Store("文档介绍")

	weblateServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.EscapedPath() {
		case "/api/projects/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"slug": "anvilcraft", "name": "AnvilCraft"},
				},
			})
		case "/api/components/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"slug":             "usage",
						"name":             "Docs Usage",
						"url":              baseURL + "/api/components/anvilcraft/docs%252Fusage/",
						"translations_url": baseURL + "/api/components/anvilcraft/docs%252Fusage/translations/",
						"project":          baseURL + "/api/projects/anvilcraft/",
						"branch":           "main",
						"filemask":         "docs/*.json",
						"template":         "docs/en_us.json",
						"source_language":  map[string]any{"code": "en_US"},
					},
				},
			})
		case "/api/users/":
			_ = json.NewEncoder(w).Encode(map[string]any{"count": 0, "results": []any{}})
		case "/api/components/anvilcraft/docs%252Fusage/translations/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"language_code":  "en_us",
						"language":       map[string]any{"code": "en_US"},
						"units_list_url": baseURL + "/api/translations/anvilcraft/docs%252Fusage/en_US/units/",
						"total":          1,
					},
					{
						"language_code":  "zh_cn",
						"language":       map[string]any{"code": "zh_Hans"},
						"units_list_url": baseURL + "/api/translations/anvilcraft/docs%252Fusage/zh_Hans/units/",
						"total":          1,
					},
				},
			})
		case "/api/translations/anvilcraft/docs%252Fusage/en_US/units/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": 301, "context": "doc.title", "source": []string{"Docs"}, "target": []string{"Docs"}, "approved": true},
				},
			})
		case "/api/translations/anvilcraft/docs%252Fusage/zh_Hans/units/":
			if failCategoryOnce.Swap(false) {
				http.Error(w, "upstream error", http.StatusBadGateway)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": 302, "context": "doc.title", "source": []string{"Docs"}, "target": []string{zhTarget.Load().(string)}, "approved": true},
				},
			})
		case "/api/suggestions/":
			http.Error(w, "suggestions unavailable", http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	}))
	defer weblateServer.Close()
	baseURL = weblateServer.URL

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

	task, err := migrator.Start(ctx, adminUser, StartInput{
		BaseURL:                   baseURL,
		APIToken:                  "tok",
		Components:                []string{"anvilcraft/docs/usage"},
		IncludeApproved:           true,
		IncludeSuggestions:        true,
		PreferWeblateTranslations: true,
		ConflictPolicy:            "skip",
	})
	if err != nil {
		t.Fatalf("启动迁移失败: %v", err)
	}
	migrator.Wait()

	failedTask, err := migrator.GetByID(ctx, task.ID)
	if err != nil || failedTask.Status != "failed" {
		t.Fatalf("分类嵌套部件首次失败应进入 failed，got (%+v, %v)", failedTask, err)
	}

	// 重试失败的分类嵌套部件，且 ListSuggestions 仍失败时应在明细消息中附带提示
	if _, err := migrator.Retry(ctx, adminUser, task.ID, "tok"); err != nil {
		t.Fatalf("重试迁移失败: %v", err)
	}
	migrator.Wait()

	retried, err := migrator.GetByID(ctx, task.ID)
	if err != nil || retried.Status != "completed" || len(retried.Items) != 1 || retried.Items[0].Status != "done" {
		t.Fatalf("重试后状态异常: (%+v, %v)", retried, err)
	}
	if !strings.Contains(retried.Items[0].Message, "（全局建议拉取失败，仅导入内联建议）") {
		t.Fatalf("全局建议拉取失败时明细应包含降级提示，got %q", retried.Items[0].Message)
	}
	proj, err := projects.FindBySlug(ctx, "anvilcraft")
	if err != nil || proj.Namespace != "docs-usage" {
		t.Fatalf("导入项目的 Namespace 应归一化为 docs-usage，got (%+v, %v)", proj, err)
	}

	// 验证 overwrite 策略会覆盖已存在部件的译文
	zhTarget.Store("文档介绍-已覆盖")
	overwriteTask, err := migrator.Start(ctx, adminUser, StartInput{
		BaseURL:                   baseURL,
		APIToken:                  "tok",
		Components:                []string{"anvilcraft/docs/usage"},
		IncludeApproved:           true,
		IncludeSuggestions:        true,
		PreferWeblateTranslations: true,
		ConflictPolicy:            "overwrite",
	})
	if err != nil {
		t.Fatalf("启动覆盖迁移失败: %v", err)
	}
	migrator.Wait()

	afterOverwrite, err := migrator.GetByID(ctx, overwriteTask.ID)
	if err != nil || afterOverwrite.Status != "completed" {
		t.Fatalf("覆盖迁移未完成: (%+v, %v)", afterOverwrite, err)
	}
	part, err := parts.FindBySlugs(ctx, "anvilcraft", "docs-usage")
	if err != nil {
		t.Fatalf("查询导入部件失败: %v", err)
	}
	zhRows, err := trans.ListTranslations(ctx, part.ID, "zh_cn")
	if err != nil || len(zhRows) != 1 || zhRows[0].TargetText != "文档介绍-已覆盖" {
		t.Fatalf("overwrite 策略未覆盖译文: (%+v, %v)", zhRows, err)
	}
}

func TestWeblateMigratorSkipsSystemAndBotUsers(t *testing.T) {
	ctx := context.Background()
	weblateServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Weblate-Version", "2026.11.2")
		switch r.URL.EscapedPath() {
		case "/api/projects/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 1,
				"results": []map[string]any{
					{"slug": "demo", "name": "Demo", "source_language": "en_US"},
				},
			})
		case "/api/components/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 1,
				"results": []map[string]any{
					{"slug": "core", "name": "Core", "project": "demo", "source_language": "en_US"},
				},
			})
		case "/api/users/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 10,
				"results": []map[string]any{
					{"username": "anonymous", "full_name": "Anonymous", "email": "noreply@weblate.org", "is_active": false, "is_bot": false},
					{"username": "weblate:commit", "full_name": "Background commit", "email": "noreply-weblate-commit@weblate.org", "is_active": true, "is_bot": true},
					{"username": "webhook:github", "full_name": "GitHub webhook", "email": "noreply-webhook-github@weblate.org", "is_active": true, "is_bot": true},
					{"username": "weblate:screenshots", "full_name": "Screenshots from repository", "email": "noreply-weblate-screenshots@weblate.org", "is_active": true, "is_bot": false},
					{"username": "mt:openai", "full_name": "OpenAI", "email": "noreply-mt-openai@weblate.org", "is_bot": true},
					{"username": "project-token-bot", "full_name": "CI Token", "email": "ci@example.com", "is_active": true, "is_bot": true},
					{"username": "deleted-user", "full_name": "Deleted", "email": "old@example.com", "is_active": false, "is_bot": false},
					{"username": "admin", "full_name": "Weblate Admin", "email": "gugle@anvilcraft.dev", "is_active": true, "is_bot": false},
					{"username": "BOTXue", "full_name": "GeT_RiGhT_D", "email": "botxue@example.com", "is_active": true, "is_bot": false},
					{"username": "legacy-user", "full_name": "Legacy Translator", "email": "legacy@example.com"},
				},
			})
		case "/api/components/demo/core/translations/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"language_code": "en_US", "total": 1},
				},
			})
		case "/api/translations/demo/core/en_US/units/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"context": "hello", "source": "Hello", "target": "Hello", "approved": true},
				},
			})
		case "/api/suggestions/":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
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

	actor := &model.User{Username: "owner", Email: "owner@example.com", PasswordHash: "h", DisplayName: "Owner", Role: "owner"}
	if err := users.Create(ctx, actor); err != nil {
		t.Fatalf("创建执行者失败: %v", err)
	}

	migrator := NewMigrator(NewHTTPWeblateClient(), users, projects, parts, trans, tasks)
	task, err := migrator.Start(ctx, actor, StartInput{
		BaseURL:                   weblateServer.URL,
		APIToken:                  "tok",
		Components:                []string{"demo/core"},
		IncludeApproved:           true,
		IncludeSuggestions:        false,
		IncludeUsers:              true,
		PreferWeblateTranslations: true,
		ConflictPolicy:            "skip",
	})
	if err != nil {
		t.Fatalf("启动迁移失败: %v", err)
	}
	migrator.Wait()

	finished, err := migrator.GetByID(ctx, task.ID)
	if err != nil || finished.Status != "completed" {
		t.Fatalf("迁移任务未完成: (%+v, %v)", finished, err)
	}
	if finished.ImportedUsers != 3 {
		t.Fatalf("期望仅导入 3 名真实用户（admin、BOTXue、legacy-user），got %d", finished.ImportedUsers)
	}

	for _, skippedName := range []string{
		"anonymous",
		"weblate:commit",
		"webhook:github",
		"weblate:screenshots",
		"mt:openai",
		"project-token-bot",
		"deleted-user",
	} {
		if _, err := users.FindByUsername(ctx, skippedName); err == nil {
			t.Fatalf("不应导入系统、机器人或停用账号 %q", skippedName)
		}
	}
	for _, keptName := range []string{"admin", "BOTXue", "legacy-user"} {
		if _, err := users.FindByUsername(ctx, keptName); err != nil {
			t.Fatalf("真实用户 %q 未导入: %v", keptName, err)
		}
	}
}

func TestProbeSkipsWeblateGlossaryDefenseInDepth(t *testing.T) {
	ctx := context.Background()
	var baseURL string

	weblateServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Weblate-Version", "5.11")
		switch r.URL.Path {
		case "/api/projects/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 1,
				"results": []map[string]any{
					{
						"slug":            "demo",
						"name":            "Org/DemoProject",
						"web":             baseURL + "/projects/demo/",
						"source_language": map[string]any{"code": "en_US"},
					},
				},
			})
		case "/api/components/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 4,
				"results": []map[string]any{
					{
						"slug":             "main",
						"name":             "Main Mod",
						"url":              baseURL + "/api/components/demo/main/",
						"translations_url": baseURL + "/api/components/demo/main/translations/",
						"is_glossary":      false,
						"file_format":      "json",
						"project":          baseURL + "/api/projects/demo/",
						"repo":             "https://github.com/Org/DemoProject",
						"branch":           "main",
						"filemask":         "assets/demo/lang/*.json",
						"template":         "assets/demo/lang/en_us.json",
						"source_language":  map[string]any{"code": "en_US"},
					},
					{
						// 场景 A：is_glossary 为 false，但 file_format 为 tbx
						"slug":            "terms-a",
						"name":            "Org/DemoProject",
						"is_glossary":     false,
						"file_format":     "tbx",
						"project":         baseURL + "/api/projects/demo/",
						"repo":            "https://github.com/Org/DemoProject",
						"filemask":        "glossary/*.xml",
						"source_language": map[string]any{"code": "en_US"},
					},
					{
						// 场景 B：is_glossary 为 false，但 filemask 指向 .tbx
						"slug":            "terms-b",
						"name":            "Glossary FileMask",
						"is_glossary":     false,
						"file_format":     "auto",
						"project":         baseURL + "/api/projects/demo/",
						"repo":            "https://github.com/Org/DemoProject",
						"filemask":        "terms/*.tbx",
						"source_language": map[string]any{"code": "en_US"},
					},
					{
						// 场景 C：slug 为 glossary 且仓库为 Weblate 内部 local: 链接
						"slug":            "glossary",
						"name":            "Org/DemoProject",
						"is_glossary":     false,
						"file_format":     "po",
						"project":         baseURL + "/api/projects/demo/",
						"repo":            "local:demo/main",
						"filemask":        "locale/*.po",
						"source_language": map[string]any{"code": "en_US"},
					},
				},
			})
		case "/api/components/demo/main/translations/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"language":      map[string]any{"code": "en_US"},
						"language_code": "en_US",
						"total":         12,
					},
				},
			})
		case "/api/users/":
			_ = json.NewEncoder(w).Encode(map[string]any{"count": 0, "results": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer weblateServer.Close()
	baseURL = weblateServer.URL

	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	_ = model.AutoMigrate(db)
	migrator := NewMigrator(
		NewHTTPWeblateClient(),
		store.NewUserStore(db),
		store.NewProjectStore(db),
		store.NewPartStore(db),
		store.NewTranslationStore(db),
		store.NewMigrationTaskStore(db),
	)
	probe, err := migrator.Probe(ctx, weblateServer.URL, "tok")
	if err != nil {
		t.Fatalf("Probe 失败: %v", err)
	}
	if len(probe.Projects) != 1 || len(probe.Projects[0].Components) != 1 || probe.Projects[0].Components[0].Slug != "main" {
		t.Fatalf("Probe 应过滤全部术语表组件并仅保留 main: %+v", probe.Projects)
	}
}



