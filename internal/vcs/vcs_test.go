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
	"sync"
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
		"push_mode":    PushModePR,
		"pr_fork_mode": PRForkModeFork,
		"fork_owner":   "transcraft-bot",
		"fork_branch":  "l10n-updates",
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

func TestAdminGitConfigPersistenceAndFallback(t *testing.T) {
	ctx := context.Background()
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

	cipher, err := secret.NewAESGCMCipher("vcs-config-test-key")
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}
	admin := store.NewAdminStore(db)
	syncer := NewPartSyncer(
		store.NewProjectStore(db),
		store.NewPartStore(db),
		store.NewTranslationStore(db),
		cipher,
		rdb,
		NewCommandGitRunner(),
		nil,
		SyncerOptions{
			Admin:           admin,
			AuthorName:      "File Bot",
			AuthorEmail:     "filebot@example.com",
			SiteGitHubToken: "ghp_file_secret_initial",
		},
	)

	// 1. 未保存 DB 配置前，回退读取启动配置文件且不泄露明文令牌
	initial, err := syncer.GetAdminGitConfig(ctx)
	if err != nil {
		t.Fatalf("读取初始 Git 配置失败: %v", err)
	}
	if initial.Source != "file" || initial.TokenSource != "file" || !initial.HasToken ||
		initial.AuthorName != "File Bot" || initial.AuthorEmail != "filebot@example.com" ||
		initial.PushMode != PushModeDirect || initial.PRBranchPrefix != DefaultPRBranchPrefix {
		t.Fatalf("初始配置文件回退异常: %+v", initial)
	}

	// 2. 无效输入应被拒绝
	if _, err := syncer.UpdateAdminGitConfig(ctx, GitConfigUpdate{
		AuthorName:  "Bot",
		AuthorEmail: "not-an-email",
		PushMode:    PushModeDirect,
	}); err == nil {
		t.Fatal("非法邮箱应被拒绝")
	}
	if _, err := syncer.UpdateAdminGitConfig(ctx, GitConfigUpdate{
		AuthorName:  "Bot",
		AuthorEmail: "bot@example.com",
		PushMode:    "unknown",
	}); err == nil {
		t.Fatal("非法 pushMode 应被拒绝")
	}
	if _, err := syncer.UpdateAdminGitConfig(ctx, GitConfigUpdate{
		AuthorName:     "Bot",
		AuthorEmail:    "bot@example.com",
		PushMode:       PushModePR,
		PRBranchPrefix: "../bad",
	}); err == nil {
		t.Fatal("非法 PR 分支前缀应被拒绝")
	}

	// 3. 首次保存不传新令牌且 clearToken=false：应将配置文件令牌加密迁移进 DB
	savedMigrated, err := syncer.UpdateAdminGitConfig(ctx, GitConfigUpdate{
		AuthorName:     "DB Bot",
		AuthorEmail:    "dbbot@example.com",
		PushMode:       PushModePR,
		PRUseFork:      true,
		ForkOwner:      "db-fork-org",
		PRBranchPrefix: "l10n",
	})
	if err != nil {
		t.Fatalf("首次保存迁移 Git 配置失败: %v", err)
	}
	if savedMigrated.Source != "database" || savedMigrated.TokenSource != "database" || !savedMigrated.HasToken ||
		savedMigrated.PushMode != PushModePR || !savedMigrated.PRUseFork || savedMigrated.ForkOwner != "db-fork-org" ||
		savedMigrated.PRBranchPrefix != "l10n" {
		t.Fatalf("保存后视图异常: %+v", savedMigrated)
	}
	rawSetting, found, err := admin.GetSetting(ctx, SettingGitConfig)
	if err != nil || !found || strings.Contains(rawSetting, "ghp_file_secret_initial") {
		t.Fatalf("数据库配置不得包含明文令牌: found=%v err=%v", found, err)
	}
	proj := &model.Project{Slug: "p", Name: "P", Namespace: "p"}
	part := &model.Part{Slug: "c", Name: "C", Namespace: "p"}
	if tok, src, err := syncer.resolveToken(ctx, proj, part); err != nil || tok != "ghp_file_secret_initial" || src != "site" {
		t.Fatalf("迁移至 DB 后的密文解密异常: tok=%q src=%q err=%v", tok, src, err)
	}

	// 4. 覆盖令牌与清空令牌
	newTok := "ghp_new_db_token_999"
	if _, err := syncer.UpdateAdminGitConfig(ctx, GitConfigUpdate{
		AuthorName:  "DB Bot",
		AuthorEmail: "dbbot@example.com",
		GitHubToken: &newTok,
		PushMode:    PushModePR,
	}); err != nil {
		t.Fatalf("更新站点令牌失败: %v", err)
	}
	if tok, src, err := syncer.resolveToken(ctx, proj, part); err != nil || tok != "ghp_new_db_token_999" || src != "site" {
		t.Fatalf("更新后站点令牌未生效: tok=%q src=%q err=%v", tok, src, err)
	}

	cleared, err := syncer.UpdateAdminGitConfig(ctx, GitConfigUpdate{
		AuthorName:  "DB Bot",
		AuthorEmail: "dbbot@example.com",
		ClearToken:  true,
		PushMode:    PushModeDirect,
	})
	if err != nil || cleared.HasToken || cleared.TokenSource != "none" {
		t.Fatalf("清空站点令牌后状态异常: (%+v, %v)", cleared, err)
	}
	if tok, src, err := syncer.resolveToken(ctx, proj, part); err != nil || tok != "" || src != "none" {
		t.Fatalf("清空后不应该再回退到文件令牌: tok=%q src=%q err=%v", tok, src, err)
	}
}

type stubPushCall struct {
	remoteURL    string
	localBranch  string
	remoteBranch string
	expectedTip  string
}

type stubGitRunner struct {
	mu      sync.Mutex
	repoURL string
	pushes  []stubPushCall
}

func (g *stubGitRunner) Clone(_ context.Context, repoURL, _, destDir, _ string) error {
	g.mu.Lock()
	g.repoURL = repoURL
	g.mu.Unlock()
	if err := os.MkdirAll(filepath.Join(destDir, ".git"), 0o755); err != nil {
		return err
	}
	return nil
}

func (g *stubGitRunner) FetchAndReset(_ context.Context, _, _, _ string) error {
	return nil
}

func (g *stubGitRunner) RemoteURL(_ context.Context, _ string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.repoURL, nil
}

func (g *stubGitRunner) FetchRemoteTip(_ context.Context, _, _, _, _ string) (string, error) {
	return "", nil
}

func (g *stubGitRunner) HeadCommit(_ context.Context, _ string) (string, error) {
	return "commit-stub-1234", nil
}

func (g *stubGitRunner) HasChanges(_ context.Context, _ string) (bool, error) {
	return true, nil
}

func (g *stubGitRunner) CommitAll(_ context.Context, _, _, _, _ string) (string, error) {
	return "commit-stub-1234", nil
}

func (g *stubGitRunner) Push(_ context.Context, _, remoteURL, localBranch, remoteBranch, expectedTip, _ string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pushes = append(g.pushes, stubPushCall{
		remoteURL:    remoteURL,
		localBranch:  localBranch,
		remoteBranch: remoteBranch,
		expectedTip:  expectedTip,
	})
	return nil
}

func TestPushBehaviorMatrixAndAutoFork(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	bareDir, seedDir := initSeededBareRepo(t, tmp)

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

	cipher, _ := secret.NewAESGCMCipher("vcs-matrix-key")
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	projects := store.NewProjectStore(db)
	parts := store.NewPartStore(db)
	trans := store.NewTranslationStore(db)

	actor := &model.User{Username: "translator", Email: "translator@example.com", PasswordHash: "h", DisplayName: "Translator"}
	_ = users.Create(ctx, actor)
	proj := &model.Project{
		Slug:              "matrix",
		Name:              "Matrix",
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
		projects, parts, trans, cipher, rdb, NewCommandGitRunner(), nil,
		SyncerOptions{
			Admin:           admin,
			WorkspaceDir:    filepath.Join(tmp, "work"),
			AuthorName:      "Bot",
			AuthorEmail:     "bot@example.com",
			SiteGitHubToken: "tok",
			AllowLocalRepo:  true,
		},
	)
	if _, err := syncer.PullPart(ctx, part.ID); err != nil {
		t.Fatalf("初始化拉取失败: %v", err)
	}

	// 1. 全局 direct + 部件 inherit => 直接推送到 main
	_ = trans.UpsertTranslation(ctx, &model.Translation{
		PartID: part.ID, LanguageCode: "zh_cn", EntryKey: "item.zinc", TargetText: "锌直推", Approved: true, Dirty: true,
		UpdatedBy: actor.Username, UpdatedByEmail: actor.Email,
	})
	if res, err := syncer.PushPart(ctx, part.ID, actor); err != nil || res.Status.EffectivePushMode != PushModeDirect {
		t.Fatalf("全局 direct + inherit 推送失败: (%+v, %v)", res, err)
	}
	execGitTest(t, seedDir, "pull", "origin", "main")
	b1, _ := os.ReadFile(filepath.Join(seedDir, "assets", "create", "lang", "zh_cn.json"))
	if !strings.Contains(string(b1), "锌直推") {
		t.Fatalf("main 分支应包含直接提交内容: %s", b1)
	}

	// 2. 全局 direct + 部件覆盖 pr + same_repo => 推送到上游仓库 transcraft/core 分支
	_ = db.Model(&model.Part{}).Where("id = ?", part.ID).Updates(map[string]any{
		"push_mode":    PushModePR,
		"pr_fork_mode": PRForkModeSameRepo,
	}).Error
	_ = trans.UpsertTranslation(ctx, &model.Translation{
		PartID: part.ID, LanguageCode: "zh_cn", EntryKey: "item.zinc", TargetText: "同仓PR", Approved: true, Dirty: true,
		UpdatedBy: actor.Username, UpdatedByEmail: actor.Email,
	})
	if res, err := syncer.PushPart(ctx, part.ID, actor); err != nil || res.Status.EffectivePushMode != PushModePR || res.Status.EffectivePRUseFork {
		t.Fatalf("部件覆盖 same_repo PR 推送失败: (%+v, %v)", res, err)
	}
	sameRepoCheck := filepath.Join(tmp, "check-same-repo")
	execGitTest(t, "", "clone", "--branch", "transcraft/core", bareDir, sameRepoCheck)
	b2, _ := os.ReadFile(filepath.Join(sameRepoCheck, "assets", "create", "lang", "zh_cn.json"))
	if !strings.Contains(string(b2), "同仓PR") {
		t.Fatalf("同仓库 PR 分支 transcraft/core 未收到译文: %s", b2)
	}

	// 3. 全局改为 pr + 部件覆盖 direct => 恢复直接推送到 main
	if _, err := syncer.UpdateAdminGitConfig(ctx, GitConfigUpdate{
		AuthorName: "Bot", AuthorEmail: "bot@example.com", PushMode: PushModePR, PRUseFork: true, PRBranchPrefix: "l10n",
	}); err != nil {
		t.Fatalf("切换全局 Git 配置失败: %v", err)
	}
	_ = db.Model(&model.Part{}).Where("id = ?", part.ID).Update("push_mode", PushModeDirect).Error
	_ = trans.UpsertTranslation(ctx, &model.Translation{
		PartID: part.ID, LanguageCode: "zh_cn", EntryKey: "item.zinc", TargetText: "部件覆盖直推", Approved: true, Dirty: true,
		UpdatedBy: actor.Username, UpdatedByEmail: actor.Email,
	})
	if res, err := syncer.PushPart(ctx, part.ID, actor); err != nil || res.Status.EffectivePushMode != PushModeDirect || res.Status.PushModeSource != "part" {
		t.Fatalf("部件覆盖 direct 推送失败: (%+v, %v)", res, err)
	}
	execGitTest(t, seedDir, "pull", "origin", "main")
	b3, _ := os.ReadFile(filepath.Join(seedDir, "assets", "create", "lang", "zh_cn.json"))
	if !strings.Contains(string(b3), "部件覆盖直推") {
		t.Fatalf("部件覆盖 direct 后 main 分支未更新: %s", b3)
	}

	// 4. 验证 HTTPPullRequestHost.EnsureFork 与 EnsurePullRequest（包含同仓库 owner:branch 前缀与自动创建 Fork 轮询）
	var (
		mu             sync.Mutex
		forkCalls      int
		forkReadyPolls int
		sameRepoHeadQ  string
		createdPRBody  map[string]any
	)
	ghAPIServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "auto-bot"})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/auto-bot/mod":
			forkReadyPolls++
			if forkReadyPolls < 2 {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"clone_url": "https://github.com/auto-bot/mod.git",
				"fork":      true,
				"owner":     map[string]any{"login": "auto-bot"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/upstream/mod/forks":
			forkCalls++
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"clone_url": "https://github.com/auto-bot/mod.git",
				"owner":     map[string]any{"login": "auto-bot"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/upstream/mod/pulls":
			sameRepoHeadQ = r.URL.Query().Get("head")
			_ = json.NewEncoder(w).Encode([]any{})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/upstream/mod/pulls":
			_ = json.NewDecoder(r.Body).Decode(&createdPRBody)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":   42,
				"html_url": "https://github.com/upstream/mod/pull/42",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghAPIServer.Close()

	prHost := NewHTTPPullRequestHost(ghAPIServer.URL)
	// 验证同仓库 Head 无冒号时，GET /pulls 查询自动补全 upstream:branch
	if _, err := prHost.EnsurePullRequest(ctx, "gh-tok", PullRequestSpec{
		Owner: "upstream", Repo: "mod", Head: "l10n/core", Base: "main", Title: "T", Body: "B",
	}); err != nil {
		t.Fatalf("同仓库 EnsurePullRequest 失败: %v", err)
	}
	mu.Lock()
	gotSameHead := sameRepoHeadQ
	mu.Unlock()
	if gotSameHead != "upstream:l10n/core" {
		t.Fatalf("同仓库查询现有 PR 时应传 head=upstream:l10n/core，got %q", gotSameHead)
	}

	// 5. 结合 stubGitRunner 与 HTTPPullRequestHost 验证空 forkOwner 下的自动 Fork + 跨仓库 PR
	stubPart := &model.Part{
		ProjectID: proj.ID,
		Slug:      "modpart",
		Name:      "Mod Part",
		Namespace: "create",
		RepoURL:   "https://github.com/upstream/mod",
		Branch:    "main",
	}
	_ = parts.Create(ctx, stubPart, proj.ReferenceLanguage)
	_ = trans.UpsertTranslation(ctx, &model.Translation{
		PartID: stubPart.ID, LanguageCode: "zh_cn", EntryKey: "item.copper", TargetText: "铜锭新",
		Dirty: true, UpdatedBy: actor.Username, UpdatedByEmail: actor.Email,
	})
	stubRunner := &stubGitRunner{}
	githubSyncer := NewPartSyncer(
		projects, parts, trans, cipher, rdb, stubRunner, prHost,
		SyncerOptions{
			Admin:           admin,
			WorkspaceDir:    filepath.Join(tmp, "work-gh"),
			SiteGitHubToken: "gh-tok",
		},
	)
	resGH, err := githubSyncer.PushPart(ctx, stubPart.ID, actor)
	if err != nil {
		t.Fatalf("自动 Fork + PR 推送失败: %v", err)
	}
	mu.Lock()
	gotForkCalls := forkCalls
	gotPRBody := createdPRBody
	mu.Unlock()
	if gotForkCalls != 1 {
		t.Fatalf("缺少 Fork 时应自动调用 POST /forks 1 次，got %d", gotForkCalls)
	}
	if resGH.PullRequestNumber != 42 || resGH.PullRequestURL != "https://github.com/upstream/mod/pull/42" ||
		resGH.Status.EffectiveForkOwner != "" || resGH.Status.EffectivePRBranch != "l10n/modpart" {
		t.Fatalf("自动 Fork PR 返回状态异常: %+v", resGH)
	}
	if gotPRBody["head"] != "auto-bot:l10n/modpart" {
		t.Fatalf("跨仓库 PR head 期望 auto-bot:l10n/modpart，got %v", gotPRBody["head"])
	}
	stubRunner.mu.Lock()
	defer stubRunner.mu.Unlock()
	if len(stubRunner.pushes) != 1 || stubRunner.pushes[0].remoteURL != "https://github.com/auto-bot/mod.git" || stubRunner.pushes[0].remoteBranch != "l10n/modpart" {
		t.Fatalf("Push 目标 Fork 地址或分支异常: %+v", stubRunner.pushes)
	}
}

