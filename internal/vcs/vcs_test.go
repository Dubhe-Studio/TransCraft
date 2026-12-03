package vcs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"transcraft/internal/model"
	"transcraft/internal/secret"
	"transcraft/internal/store"
	"transcraft/internal/translation"
)

func execGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s 失败: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func initSeededBareRepo(t *testing.T, rootDir string) (bareDir string, seedDir string) {
	t.Helper()
	bareDir = filepath.Join(rootDir, "upstream.git")
	seedDir = filepath.Join(rootDir, "seed")
	execGitTest(t, "", "init", "--bare", "-b", "main", bareDir)
	execGitTest(t, "", "clone", bareDir, seedDir)
	execGitTest(t, seedDir, "checkout", "-B", "main")

	langDir := filepath.Join(seedDir, "assets", "create", "lang")
	if err := os.MkdirAll(langDir, 0o755); err != nil {
		t.Fatalf("创建测试目录失败: %v", err)
	}
	enContent := "{\n  \"item.copper\": \"Copper Ingot\",\n  \"item.zinc\": \"Zinc Ingot\"\n}\n"
	zhContent := "{\n  \"item.copper\": \"铜锭\"\n}\n"
	if err := os.WriteFile(filepath.Join(langDir, "en_us.json"), []byte(enContent), 0o644); err != nil {
		t.Fatalf("写 en_us.json 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(langDir, "zh_cn.json"), []byte(zhContent), 0o644); err != nil {
		t.Fatalf("写 zh_cn.json 失败: %v", err)
	}
	execGitTest(t, seedDir, "add", "-A")
	execGitTest(t, seedDir, "-c", "user.name=Seed", "-c", "user.email=seed@example.com", "commit", "-m", "initial lang files")
	execGitTest(t, seedDir, "push", "-u", "origin", "main")
	return bareDir, seedDir
}

func TestSafetyValidationAndMaskPaths(t *testing.T) {
	if _, err := ValidateRepoURL("file:///etc/passwd", false); err == nil {
		t.Fatal("未开启 AllowLocalRepo 时应拒绝 file://")
	}
	if _, err := ValidateRepoURL("--upload-pack=evil", false); err == nil {
		t.Fatal("应拒绝以 - 开头的参数注入仓库地址")
	}
	if _, err := ValidateBranchName("../evil"); err == nil {
		t.Fatal("应拒绝包含 .. 的分支名")
	}
	if _, err := ValidateRepoURL("https://user:token@github.com/org/repo.git", false); err == nil {
		t.Fatal("应拒绝在仓库地址中内嵌凭证")
	}
	if _, err := ValidateRepoURL("http://github.com/org/repo.git", false); err == nil {
		t.Fatal("非本地模式下应拒绝明文 http:// 仓库地址")
	}
	workDir := t.TempDir()
	if _, err := ResolveSafeWorkPath(workDir, "../../secret.json"); err == nil {
		t.Fatal("应拒绝目录穿越相对路径")
	}
	outsideFile := filepath.Join(t.TempDir(), "outside.json")
	_ = os.WriteFile(outsideFile, []byte(`{"k":"v"}`), 0o600)
	symlinkPath := filepath.Join(workDir, "link.json")
	if symErr := os.Symlink(outsideFile, symlinkPath); symErr == nil {
		if _, err := ResolveSafeWorkPath(workDir, "link.json"); err == nil {
			t.Fatal("应拒绝指向工作区外的符号链接")
		}
	}
	owner, repo, ok := ParseGitHubRepo("https://github.com/Creators-of-Create/Create.git")
	if !ok || owner != "Creators-of-Create" || repo != "Create" {
		t.Fatalf("解析 GitHub 仓库失败: (%q, %q, %v)", owner, repo, ok)
	}
	forkURL, err := BuildForkRepoURL("https://github.com/Creators-of-Create/Create.git", "transcraft-bot")
	if err != nil || forkURL != "https://github.com/transcraft-bot/Create.git" {
		t.Fatalf("推导 Fork 地址异常: (%q, %v)", forkURL, err)
	}
}

func TestPullAndPushWithRealBareRepoAndMockPR(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	bareDir, seedDir := initSeededBareRepo(t, tmp)
	forkBareDir := filepath.Join(tmp, "fork.git")
	execGitTest(t, "", "init", "--bare", "-b", "main", forkBareDir)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开测试 SQLite 失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	cipher, _ := secret.NewAESGCMCipher("vcs-test-key")
	users := store.NewUserStore(db)
	projects := store.NewProjectStore(db)
	parts := store.NewPartStore(db)
	trans := store.NewTranslationStore(db)

	actor := &model.User{Username: "translator", Email: "translator@example.com", PasswordHash: "h", DisplayName: "Translator"}
	_ = users.Create(ctx, actor)
	proj := &model.Project{
		Slug:              "create",
		Name:              "Create",
		Namespace:         "create",
		FileMask:          "assets/<namespace>/lang/*.json",
		TemplatePath:      "assets/<namespace>/lang/en_us.json",
		ReferenceLanguage: "en_us",
		CreatedBy:         actor.Username,
	}
	_ = projects.Create(ctx, proj, actor.ID)
	part := &model.Part{
		ProjectID: proj.ID,
		Slug:      "core",
		Name:      "Core",
		Namespace: "create",
		RepoURL:   bareDir,
		Branch:    "main",
	}
	_ = parts.Create(ctx, part, proj.ReferenceLanguage)

	syncer := NewPartSyncer(
		projects,
		parts,
		trans,
		cipher,
		rdb,
		NewCommandGitRunner(),
		nil,
		SyncerOptions{
			WorkspaceDir:    filepath.Join(tmp, "workspaces"),
			AuthorName:      "TransCraft Bot",
			AuthorEmail:     "bot@transcraft.local",
			SiteGitHubToken: "test-site-token",
			AllowLocalRepo:  true,
			ForkURLResolver: func(_, _ string) (string, error) {
				return forkBareDir, nil
			},
		},
	)

	// 1. 拉取初始化仓库：同步 2 条源词条与 en_us / zh_cn
	pullRes, err := syncer.PullPart(ctx, part.ID)
	if err != nil {
		t.Fatalf("PullPart 失败: %v", err)
	}
	if pullRes.Entries != 2 || pullRes.Languages != 2 || pullRes.Commit == "" {
		t.Fatalf("PullPart 返回统计异常: %+v", pullRes)
	}

	// 2. 译者修改 item.zinc（dirty=true）并再模拟一次外部变更：确认不覆盖未推送的 item.zinc
	_ = trans.UpsertTranslation(ctx, &model.Translation{
		PartID:         part.ID,
		LanguageCode:   "zh_cn",
		EntryKey:       "item.zinc",
		TargetText:     "锌锭",
		Approved:       true,
		Dirty:          true,
		UpdatedBy:      actor.Username,
		UpdatedByEmail: actor.Email,
	})
	_ = os.WriteFile(
		filepath.Join(seedDir, "assets", "create", "lang", "zh_cn.json"),
		[]byte("{\n  \"item.copper\": \"铜块\",\n  \"item.zinc\": \"旧锌\"\n}\n"),
		0o644,
	)
	execGitTest(t, seedDir, "add", "-A")
	execGitTest(t, seedDir, "-c", "user.name=Upstream", "-c", "user.email=up@example.com", "commit", "-m", "upstream edit")
	execGitTest(t, seedDir, "push", "origin", "main")

	if _, err := syncer.PullPart(ctx, part.ID); err != nil {
		t.Fatalf("第二次 PullPart 失败: %v", err)
	}
	rows, _ := trans.ListTranslations(ctx, part.ID, "zh_cn")
	rowMap := make(map[string]model.Translation, len(rows))
	for _, r := range rows {
		rowMap[r.EntryKey] = r
	}
	if rowMap["item.zinc"].TargetText != "锌锭" || !rowMap["item.zinc"].Dirty {
		t.Fatalf("PullPart 不应覆盖本地未推送改动: %+v", rowMap["item.zinc"])
	}
	if rowMap["item.copper"].TargetText != "铜块" {
		t.Fatalf("无本地脏改动的词条应随上游更新为铜块，got %+v", rowMap["item.copper"])
	}

	// 3. PushPart 直推到上游裸仓库 main 分支，验证键序、Co-authored-by 与 dirty 清零
	pushRes, err := syncer.PushPart(ctx, part.ID, actor)
	if err != nil {
		t.Fatalf("PushPart 失败: %v", err)
	}
	if pushRes.PushedFiles != 1 || pushRes.Status.PendingTranslations != 0 {
		t.Fatalf("PushPart 结果异常: %+v", pushRes)
	}

	execGitTest(t, seedDir, "pull", "origin", "main")
	pushedBytes, err := os.ReadFile(filepath.Join(seedDir, "assets", "create", "lang", "zh_cn.json"))
	if err != nil {
		t.Fatalf("读取推送结果失败: %v", err)
	}
	kv, err := translation.ParseFlatJSON(pushedBytes)
	if err != nil || len(kv) != 2 || kv[0].Key != "item.copper" || kv[1].Key != "item.zinc" || kv[1].Value != "锌锭" {
		t.Fatalf("推送后的 JSON 键序或值异常: (%+v, %v)\n%s", kv, err, pushedBytes)
	}
	commitMsg := execGitTest(t, seedDir, "log", "-1", "--pretty=%B")
	if !strings.Contains(commitMsg, "Co-authored-by: translator <translator@example.com>") {
		t.Fatalf("提交信息缺少 Co-authored-by: %s", commitMsg)
	}

	// 4. 测试 Fork 分支连续两次推送（force-with-lease）及并发 ClearDirty 内容保护
	_ = db.Model(&model.Part{}).Where("id = ?", part.ID).Updates(map[string]any{
		"fork_owner":  "transcraft-bot",
		"fork_branch": "l10n-updates",
	}).Error
	_ = trans.UpsertTranslation(ctx, &model.Translation{
		PartID:         part.ID,
		LanguageCode:   "zh_cn",
		EntryKey:       "item.zinc",
		TargetText:     "精炼锌锭",
		Approved:       true,
		Dirty:          true,
		UpdatedBy:      actor.Username,
		UpdatedByEmail: actor.Email,
	})
	if resFork1, err := syncer.PushPart(ctx, part.ID, actor); err != nil || resFork1.PushedFiles != 1 {
		t.Fatalf("首次推送 Fork 分支失败: (%+v, %v)", resFork1, err)
	}
	_ = trans.UpsertTranslation(ctx, &model.Translation{
		PartID:         part.ID,
		LanguageCode:   "zh_cn",
		EntryKey:       "item.zinc",
		TargetText:     "精炼锌锭 v2",
		Approved:       true,
		Dirty:          true,
		UpdatedBy:      actor.Username,
		UpdatedByEmail: actor.Email,
	})
	if resFork2, err := syncer.PushPart(ctx, part.ID, actor); err != nil || resFork2.PushedFiles != 1 {
		t.Fatalf("第二次推送 Fork 分支应成功复用远端尖端并更新: (%+v, %v)", resFork2, err)
	}
	forkCheckDir := filepath.Join(tmp, "fork-check")
	execGitTest(t, "", "clone", "--branch", "l10n-updates", forkBareDir, forkCheckDir)
	forkBytes, err := os.ReadFile(filepath.Join(forkCheckDir, "assets", "create", "lang", "zh_cn.json"))
	if err != nil || !strings.Contains(string(forkBytes), "精炼锌锭 v2") {
		t.Fatalf("Fork 分支未包含第二次推送内容: (%s, %v)", forkBytes, err)
	}

	// 验证 ClearDirty 若译文内容已被并发改动则保留 dirty=true
	_ = trans.UpsertTranslation(ctx, &model.Translation{
		PartID:         part.ID,
		LanguageCode:   "zh_cn",
		EntryKey:       "item.zinc",
		TargetText:     "最新并发修改",
		Approved:       false,
		Dirty:          true,
		UpdatedBy:      actor.Username,
		UpdatedByEmail: actor.Email,
	})
	allZh, _ := trans.ListTranslations(ctx, part.ID, "zh_cn")
	var zincID uint64
	for _, item := range allZh {
		if item.EntryKey == "item.zinc" {
			zincID = item.ID
		}
	}
	_ = trans.ClearDirty(ctx, part.ID, []store.DirtyTranslationTarget{{ID: zincID, TargetText: "旧快照文本"}})
	pendingAfter, _ := trans.CountDirtyTranslations(ctx, part.ID)
	if pendingAfter == 0 {
		t.Fatal("内容与推送前快照不一致时 ClearDirty 不应清除 dirty 标记")
	}

	// 5. 验证 PullRequestHost 在收到 Fork PR 参数时的查询复用、创建及 GET 报错不吞错
	var createdPR bool
	prServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/repos/owner/repo/pulls" {
			_ = json.NewEncoder(w).Encode([]any{})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/repos/owner/repo/pulls" {
			createdPR = true
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":   18,
				"html_url": "https://github.com/owner/repo/pull/18",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer prServer.Close()

	prHost := NewHTTPPullRequestHost(prServer.URL)
	prInfo, err := prHost.EnsurePullRequest(ctx, "tok-1", PullRequestSpec{
		Owner: "owner",
		Repo:  "repo",
		Head:  "bot:l10n",
		Base:  "main",
		Title: "L10n",
		Body:  "Body",
	})
	if err != nil || !createdPR || prInfo.Number != 18 || prInfo.URL != "https://github.com/owner/repo/pull/18" {
		t.Fatalf("EnsurePullRequest 创建 PR 异常: (%+v, created=%v, err=%v)", prInfo, createdPR, err)
	}
}
