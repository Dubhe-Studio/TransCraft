package httpapi

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	"transcraft/internal/translation"
	"transcraft/internal/vcs"
)

func execHTTPGit(t *testing.T, dir string, args ...string) string {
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

func setupPhase4Server(t *testing.T) (*server.Hertz, *auth.Authenticator, *testCodeCapture, string, string) {
	t.Helper()
	tmp := t.TempDir()
	bareDir := filepath.Join(tmp, "repo.git")
	seedDir := filepath.Join(tmp, "seed")
	execHTTPGit(t, "", "init", "--bare", "-b", "main", bareDir)
	execHTTPGit(t, "", "clone", bareDir, seedDir)
	execHTTPGit(t, seedDir, "checkout", "-B", "main")
	langDir := filepath.Join(seedDir, "assets", "demo", "lang")
	if err := os.MkdirAll(langDir, 0o755); err != nil {
		t.Fatalf("创建测试语言目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(langDir, "en_us.json"), []byte("{\"k1\":\"Hello\"}\n"), 0o644); err != nil {
		t.Fatalf("写测试模板失败: %v", err)
	}
	execHTTPGit(t, seedDir, "add", "-A")
	execHTTPGit(t, seedDir, "-c", "user.name=Init", "-c", "user.email=init@example.com", "commit", "-m", "init")
	execHTTPGit(t, seedDir, "push", "-u", "origin", "main")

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

	cipher, err := secret.NewAESGCMCipher("http-phase4-test-key")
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
	syncer := vcs.NewPartSyncer(
		projects, parts, trans, cipher, rdb,
		vcs.NewCommandGitRunner(), nil,
		vcs.SyncerOptions{
			Admin:          admin,
			WorkspaceDir:   filepath.Join(tmp, "work"),
			AllowLocalRepo: true,
		},
	)
	sessions := auth.NewRedisSessionStore(rdb)
	capture := &testCodeCapture{}
	authenticator := auth.NewAuthenticator(users, admin, sessions, capture, cipher, auth.NewGitHubClient("", ""), time.Hour)

	srv := NewServer("127.0.0.1:0", &Deps{
		Users:     users,
		Admin:     admin,
		Projects:  projects,
		Parts:     parts,
		Trans:     engine,
		VCS:       syncer,
		Access:    checker,
		Auth:      authenticator,
		PublicURL: "http://127.0.0.1:8080",
	})
	return srv, authenticator, capture, bareDir, seedDir
}

func TestPhase4VcsHTTPWorkflow(t *testing.T) {
	srv, authenticator, capture, bareDir, seedDir := setupPhase4Server(t)

	owner := registerTestUser(t, authenticator, capture, "vcsowner", "vo@example.com")
	translator := registerTestUser(t, authenticator, capture, "vcstrans", "vt@example.com")

	_, projRaw := doJSONRequest(t, srv, "POST", "/api/projects", owner.Token, map[string]any{
		"slug":              "demo",
		"name":              "Demo",
		"namespace":         "demo",
		"fileMask":          "assets/<namespace>/lang/*.json",
		"templatePath":      "assets/<namespace>/lang/en_us.json",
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
		"namespace": "demo",
		"repoUrl":   bareDir,
		"branch":    "main",
	})
	var part partView
	if err := json.Unmarshal(partRaw, &part); err != nil {
		t.Fatalf("解析部件失败: %v", err)
	}

	// 普通译者无权触发拉取
	status, _ := doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/vcs/pull", part.ID), translator.Token, nil)
	if status != consts.StatusForbidden {
		t.Fatalf("普通译者触发 pull 应返回 403，got %d", status)
	}

	// 配置部件令牌（接口绝不回显明文）
	status, tokBody := doJSONRequest(t, srv, "PUT", fmt.Sprintf("/api/parts/%d/vcs/token", part.ID), owner.Token, map[string]any{
		"token": "ghp_secret_part_token_123",
	})
	if status != consts.StatusOK || !bytes.Contains(tokBody, []byte(`"tokenSource":"part"`)) || bytes.Contains(tokBody, []byte("ghp_secret_part_token_123")) {
		t.Fatalf("更新部件令牌响应异常: status=%d body=%s", status, tokBody)
	}

	// 拉取同步 -> 编辑译文 -> 推送到仓库
	status, pullBody := doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/vcs/pull", part.ID), owner.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(pullBody, []byte(`"entries":1`)) {
		t.Fatalf("拉取同步失败: status=%d body=%s", status, pullBody)
	}

	// 维护者添加 zh_cn 目标语言
	status, _ = doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/languages", part.ID), owner.Token, map[string]string{"code": "zh_cn"})
	if status != consts.StatusOK {
		t.Fatalf("添加部件语言失败: %d", status)
	}

	status, _ = doJSONRequest(t, srv, "PUT", fmt.Sprintf("/api/parts/%d/entries/k1?lang=zh_cn", part.ID), translator.Token, map[string]string{
		"text": "你好",
	})
	if status != consts.StatusNoContent {
		t.Fatalf("保存译文失败: %d", status)
	}

	status, stBody := doJSONRequest(t, srv, "GET", fmt.Sprintf("/api/parts/%d/vcs/status", part.ID), owner.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(stBody, []byte(`"pendingTranslations":1`)) {
		t.Fatalf("查询待推送统计异常: status=%d body=%s", status, stBody)
	}

	status, pushBody := doJSONRequest(t, srv, "POST", fmt.Sprintf("/api/parts/%d/vcs/push", part.ID), owner.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(pushBody, []byte(`"pushedFiles":1`)) {
		t.Fatalf("推送到仓库失败: status=%d body=%s", status, pushBody)
	}

	// 验证上游仓库确实收到 zh_cn.json 提交
	execHTTPGit(t, seedDir, "pull", "origin", "main")
	content, err := os.ReadFile(filepath.Join(seedDir, "assets", "demo", "lang", "zh_cn.json"))
	if err != nil || !bytes.Contains(content, []byte("你好")) {
		t.Fatalf("仓库未收到推送译文文件: err=%v content=%s", err, content)
	}

	// 验证 Webhook 签名拦截与带签名 push 放行
	hookBody := []byte(`{"ref":"refs/heads/main"}`)
	badHook := ut.PerformRequest(
		srv.Engine,
		"POST",
		fmt.Sprintf("/api/webhooks/git/%d", part.ID),
		&ut.Body{Body: bytes.NewReader(hookBody), Len: len(hookBody)},
		ut.Header{Key: "Content-Type", Value: "application/json"},
		ut.Header{Key: "X-GitHub-Event", Value: "push"},
		ut.Header{Key: "X-Hub-Signature-256", Value: "sha256=deadbeef"},
	).Result()
	if badHook.StatusCode() != consts.StatusUnauthorized {
		t.Fatalf("非法 Webhook 签名应返回 401，got %d", badHook.StatusCode())
	}

	mac := hmac.New(sha256.New, []byte("ghp_secret_part_token_123"))
	_, _ = mac.Write(hookBody)
	goodSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	goodHook := ut.PerformRequest(
		srv.Engine,
		"POST",
		fmt.Sprintf("/api/webhooks/git/%d", part.ID),
		&ut.Body{Body: bytes.NewReader(hookBody), Len: len(hookBody)},
		ut.Header{Key: "Content-Type", Value: "application/json"},
		ut.Header{Key: "X-GitHub-Event", Value: "push"},
		ut.Header{Key: "X-Hub-Signature-256", Value: goodSig},
	).Result()
	if goodHook.StatusCode() != consts.StatusOK {
		t.Fatalf("合法签名 Webhook 触发同步失败: status=%d body=%s", goodHook.StatusCode(), goodHook.Body())
	}
}

func TestPhase4AdminGitConfigAndPartOverridesHTTP(t *testing.T) {
	srv, authenticator, capture, bareDir, _ := setupPhase4Server(t)

	owner := registerTestUser(t, authenticator, capture, "gitcfgowner", "gco@example.com")
	translator := registerTestUser(t, authenticator, capture, "gitcfguser", "gcu@example.com")

	// 1. 普通用户禁止读写管理后台 Git 配置
	if status, _ := doJSONRequest(t, srv, "GET", "/api/admin/git-config", translator.Token, nil); status != consts.StatusForbidden {
		t.Fatalf("普通用户 GET /api/admin/git-config 应返回 403，got %d", status)
	}
	if status, _ := doJSONRequest(t, srv, "PUT", "/api/admin/git-config", translator.Token, map[string]any{
		"authorName": "X", "authorEmail": "x@example.com", "pushMode": "pr",
	}); status != consts.StatusForbidden {
		t.Fatalf("普通用户 PUT /api/admin/git-config 应返回 403，got %d", status)
	}

	// 2. 管理员更新全局 Git 配置（令牌绝不回显明文）
	status, putGitBody := doJSONRequest(t, srv, "PUT", "/api/admin/git-config", owner.Token, map[string]any{
		"authorName":     "Global Bot",
		"authorEmail":    "globalbot@example.com",
		"githubToken":    "ghp_global_secret_http_888",
		"pushMode":       "pr",
		"prUseFork":      true,
		"forkOwner":      "org-fork",
		"prBranchPrefix": "tr",
	})
	if status != consts.StatusOK || bytes.Contains(putGitBody, []byte("ghp_global_secret_http_888")) {
		t.Fatalf("保存全局 Git 配置异常: status=%d body=%s", status, putGitBody)
	}
	var gitCfg vcs.GitAdminConfig
	if err := json.Unmarshal(putGitBody, &gitCfg); err != nil {
		t.Fatalf("解析全局 Git 配置失败: %v", err)
	}
	if !gitCfg.HasToken || gitCfg.TokenSource != "database" || gitCfg.Source != "database" ||
		gitCfg.PushMode != vcs.PushModePR || !gitCfg.PRUseFork || gitCfg.ForkOwner != "org-fork" || gitCfg.PRBranchPrefix != "tr" {
		t.Fatalf("全局 Git 配置返回值不符合预期: %+v", gitCfg)
	}

	// 3. 创建项目与部件（继承全局配置），校验部件级 VCS 有效配置
	_, projRaw := doJSONRequest(t, srv, "POST", "/api/projects", owner.Token, map[string]any{
		"slug":              "cfgproj",
		"name":              "CfgProj",
		"namespace":         "demo",
		"fileMask":          "assets/<namespace>/lang/*.json",
		"templatePath":      "assets/<namespace>/lang/en_us.json",
		"referenceLanguage": "en_us",
	})
	var proj projectDetailView
	_ = json.Unmarshal(projRaw, &proj)

	status, partRaw := doJSONRequest(t, srv, "POST", "/api/parts", owner.Token, map[string]any{
		"projectId":  proj.ID,
		"slug":       "modpart",
		"name":       "Mod Part",
		"namespace":  "demo",
		"repoUrl":    bareDir,
		"branch":     "main",
		"pushMode":   "",
		"prForkMode": "",
	})
	if status != consts.StatusOK {
		t.Fatalf("创建部件失败: status=%d body=%s", status, partRaw)
	}
	var part partView
	_ = json.Unmarshal(partRaw, &part)

	status, vcsStRaw := doJSONRequest(t, srv, "GET", fmt.Sprintf("/api/parts/%d/vcs/status", part.ID), owner.Token, nil)
	if status != consts.StatusOK {
		t.Fatalf("读取部件 VCS 状态失败: status=%d body=%s", status, vcsStRaw)
	}
	var vcsSt vcs.SyncStatus
	_ = json.Unmarshal(vcsStRaw, &vcsSt)
	if vcsSt.EffectivePushMode != vcs.PushModePR || vcsSt.PushModeSource != "site" ||
		!vcsSt.EffectivePRUseFork || vcsSt.PRForkModeSource != "site" ||
		vcsSt.EffectiveForkOwner != "org-fork" || vcsSt.EffectivePRBranch != "tr/modpart" {
		t.Fatalf("部件继承全局推送配置不符合预期: %+v", vcsSt)
	}

	// 4. 更新部件覆盖策略并验证 PartDetail、ProjectProgress 与 VCS 状态一致
	status, updPartRaw := doJSONRequest(t, srv, "PUT", fmt.Sprintf("/api/parts/%d", part.ID), owner.Token, map[string]any{
		"projectId":  proj.ID,
		"slug":       "modpart",
		"name":       "Mod Part",
		"namespace":  "demo",
		"repoUrl":    bareDir,
		"branch":     "main",
		"pushMode":   "direct",
		"prForkMode": "same_repo",
	})
	if status != consts.StatusOK {
		t.Fatalf("更新部件覆盖策略失败: status=%d body=%s", status, updPartRaw)
	}

	status, detailRaw := doJSONRequest(t, srv, "GET", fmt.Sprintf("/api/parts/%d", part.ID), owner.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(detailRaw, []byte(`"pushMode":"direct"`)) || !bytes.Contains(detailRaw, []byte(`"prForkMode":"same_repo"`)) {
		t.Fatalf("PartDetail 未透出覆盖策略: status=%d body=%s", status, detailRaw)
	}
	status, progRaw := doJSONRequest(t, srv, "GET", fmt.Sprintf("/api/projects/%d/progress?lang=en_us", proj.ID), owner.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(progRaw, []byte(`"pushMode":"direct"`)) || !bytes.Contains(progRaw, []byte(`"prForkMode":"same_repo"`)) {
		t.Fatalf("ProjectProgress 未透出覆盖策略: status=%d body=%s", status, progRaw)
	}

	status, vcsSt2Raw := doJSONRequest(t, srv, "GET", fmt.Sprintf("/api/parts/%d/vcs/status", part.ID), owner.Token, nil)
	if status != consts.StatusOK {
		t.Fatalf("重新读取部件 VCS 状态失败: %d", status)
	}
	var vcsSt2 vcs.SyncStatus
	_ = json.Unmarshal(vcsSt2Raw, &vcsSt2)
	if vcsSt2.EffectivePushMode != vcs.PushModeDirect || vcsSt2.PushModeSource != "part" || vcsSt2.PRForkModeSource != "part" || vcsSt2.EffectivePRUseFork {
		t.Fatalf("部件覆盖生效状态异常: %+v", vcsSt2)
	}
}

