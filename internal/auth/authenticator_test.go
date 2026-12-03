package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"transcraft/internal/model"
	"transcraft/internal/secret"
	"transcraft/internal/store"
)

type capturedCodeSender struct {
	lastEmail string
	lastCode  string
}

func (s *capturedCodeSender) SendEmailCode(_ context.Context, email, code string) error {
	s.lastEmail = email
	s.lastCode = code
	return nil
}

func setupAuthTestEnv(t *testing.T, gh GitHubClient) (*Authenticator, *capturedCodeSender, store.AdminStore) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开测试 SQLite 失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("自动迁移失败: %v", err)
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	cipher, err := secret.NewAESGCMCipher("auth-test-key")
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	sessions := NewRedisSessionStore(rdb)
	sender := &capturedCodeSender{}
	authenticator := NewAuthenticator(users, admin, sessions, sender, cipher, gh, time.Hour)
	return authenticator, sender, admin
}

func TestSafeRedirectPath(t *testing.T) {
	cases := map[string]string{
		"/dashboard":        "/dashboard",
		"/projects/create":  "/projects/create",
		"//evil.com":        "/dashboard",
		`/\evil.com`:        "/dashboard",
		"https://evil.com":  "/dashboard",
		"/bad\npath":        "/dashboard",
		"relative":          "/dashboard",
		"":                  "/dashboard",
	}
	for input, want := range cases {
		if got := SafeRedirectPath(input); got != want {
			t.Fatalf("SafeRedirectPath(%q) = %q，期望 %q", input, got, want)
		}
	}
}

func TestRegisterLoginAndChangePassword(t *testing.T) {
	ctx := context.Background()
	auth, sender, admin := setupAuthTestEnv(t, NewGitHubClient("", ""))

	if err := auth.SetRegisterInviteRequired(ctx, true); err != nil {
		t.Fatalf("开启邀请码开关失败: %v", err)
	}
	if err := auth.SendEmailCode(ctx, "Alice@Example.com"); err != nil {
		t.Fatalf("发送验证码失败: %v", err)
	}
	if sender.lastCode == "" || sender.lastEmail != "alice@example.com" {
		t.Fatalf("验证码未记录到发送器: email=%q code=%q", sender.lastEmail, sender.lastCode)
	}

	// 首位注册用户免邀请码且自动获得 owner 角色
	first, err := auth.Register(ctx, RegisterInput{
		Username:  "alice",
		Email:     "alice@example.com",
		Password:  "secret123",
		EmailCode: sender.lastCode,
	})
	if err != nil {
		t.Fatalf("首位用户注册失败: %v", err)
	}
	if first.User.Role != "owner" || first.Token == "" {
		t.Fatalf("注册结果异常: %+v", first)
	}

	// 登录并签发第二条会话令牌
	secondLogin, err := auth.Login(ctx, "alice@example.com", "secret123")
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if err := auth.ChangePassword(ctx, first.User.ID, secondLogin.Token, "secret123", "newpass456"); err != nil {
		t.Fatalf("修改密码失败: %v", err)
	}

	// 当前会话令牌保留有效，历史会话令牌被注销
	if _, err := auth.ResolveSession(ctx, secondLogin.Token); err != nil {
		t.Fatalf("改密后当前会话应保持有效: %v", err)
	}
	if _, err := auth.ResolveSession(ctx, first.Token); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("改密后旧会话应失效，got %v", err)
	}

	// 旧密码不可再登录，新密码可以登录
	if _, err := auth.Login(ctx, "alice", "secret123"); err == nil {
		t.Fatal("修改密码后旧密码不应再通过校验")
	}
	if _, err := auth.Login(ctx, "alice", "newpass456"); err != nil {
		t.Fatalf("新密码登录失败: %v", err)
	}

	// 验证第二个用户在开启邀请码且缺少邀请码时被拦截
	if err := auth.SendEmailCode(ctx, "bob@example.com"); err != nil {
		t.Fatalf("发送第二封验证码失败: %v", err)
	}
	if _, err := auth.Register(ctx, RegisterInput{
		Username:  "bob",
		Email:     "bob@example.com",
		Password:  "secret123",
		EmailCode: sender.lastCode,
	}); err == nil {
		t.Fatal("开启邀请码后缺少邀请码不应注册成功")
	}
	if err := admin.CreateInvite(ctx, &model.InviteCode{Code: "INV-TEST", CreatedBy: first.User.ID}); err != nil {
		t.Fatalf("写入邀请码失败: %v", err)
	}
	if err := auth.SendEmailCode(ctx, "bob@example.com"); err != nil {
		t.Fatalf("重发验证码失败: %v", err)
	}
	second, err := auth.Register(ctx, RegisterInput{
		Username:   "bob",
		Email:      "bob@example.com",
		Password:   "secret123",
		EmailCode:  sender.lastCode,
		InviteCode: "INV-TEST",
	})
	if err != nil {
		t.Fatalf("凭邀请码注册失败: %v", err)
	}
	if second.User.Role != "user" {
		t.Fatalf("第二位用户角色应为 user，got %q", second.User.Role)
	}
}

func TestGitHubDeviceFlowAndWebOAuth(t *testing.T) {
	ctx := context.Background()
	var pollStep atomic.Int32
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "dev-code-1",
				"user_code":        "ABCD-1234",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         5,
			})
		case "/login/oauth/access_token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if r.Form.Get("grant_type") == "urn:ietf:params:oauth:grant-type:device_code" {
				step := pollStep.Add(1)
				switch step {
				case 1:
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
				case 2:
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "slow_down", "interval": 10})
				default:
					_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_device_tok"})
				}
				return
			}
			if r.Form.Get("client_secret") != "super-secret-value" || r.Form.Get("code") != "oauth-code-9" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "bad_verification_code"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_oauth_tok"})
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         4242,
				"login":      "octocat",
				"name":       "GitHub Octocat",
				"avatar_url": "https://avatars.example.com/u/4242",
				"email":      "",
			})
		case "/user/emails":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"email": "octocat@example.com", "primary": true, "verified": true},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	auth, _, _ := setupAuthTestEnv(t, NewGitHubClient(mockServer.URL, mockServer.URL))
	origin := "http://127.0.0.1:8080"

	// 1. 启用 GitHub 且不配 Secret -> Device Flow
	adminCfg, err := auth.UpdateGitHubAdminConfig(ctx, GitHubConfigUpdate{
		Enabled:  true,
		ClientID: DefaultGitHubClientID,
	}, origin)
	if err != nil {
		t.Fatalf("启用 GitHub 登录失败: %v", err)
	}
	if adminCfg.Mode != "device_flow" || adminCfg.HasClientSecret {
		t.Fatalf("默认仅配 ClientID 应为 device_flow，got %+v", adminCfg)
	}

	devStart, err := auth.StartGitHubDeviceFlow(ctx)
	if err != nil || devStart.UserCode != "ABCD-1234" {
		t.Fatalf("启动 Device Flow 失败: (%+v, %v)", devStart, err)
	}
	p1, err := auth.PollGitHubDeviceFlow(ctx, devStart.DeviceCode)
	if err != nil || p1.Status != "pending" {
		t.Fatalf("第一次轮询期望 pending，got (%+v, %v)", p1, err)
	}
	p2, err := auth.PollGitHubDeviceFlow(ctx, devStart.DeviceCode)
	if err != nil || p2.Status != "slow_down" || p2.Interval != 10 {
		t.Fatalf("第二次轮询期望 slow_down，got (%+v, %v)", p2, err)
	}
	p3, err := auth.PollGitHubDeviceFlow(ctx, devStart.DeviceCode)
	if err != nil || p3.Status != "authorized" || p3.Login == nil || p3.Login.User.Username != "octocat" {
		t.Fatalf("第三次轮询期望授权成功，got (%+v, %v)", p3, err)
	}

	// 2. 配置 Client Secret -> Web OAuth
	secretVal := "super-secret-value"
	oauthAdminCfg, err := auth.UpdateGitHubAdminConfig(ctx, GitHubConfigUpdate{
		Enabled:      true,
		ClientID:     DefaultGitHubClientID,
		ClientSecret: &secretVal,
	}, origin)
	if err != nil || oauthAdminCfg.Mode != "oauth" || !oauthAdminCfg.HasClientSecret {
		t.Fatalf("切换为 OAuth 失败: (%+v, %v)", oauthAdminCfg, err)
	}

	authz, err := auth.StartGitHubOAuthAuthorize(ctx, origin, "//evil.com")
	if err != nil {
		t.Fatalf("生成 OAuth 授权地址失败: %v", err)
	}
	parsedAuthz, err := url.Parse(authz.AuthorizeURL)
	if err != nil || parsedAuthz.Query().Get("state") != authz.State {
		t.Fatalf("OAuth 授权地址异常: %q", authz.AuthorizeURL)
	}

	cbRes, err := auth.CompleteGitHubOAuthCallback(ctx, origin, "oauth-code-9", authz.State)
	if err != nil {
		t.Fatalf("OAuth 回调兑换失败: %v", err)
	}
	if cbRes.RedirectPath != "/dashboard" || cbRes.Login.User.ID != p3.Login.User.ID {
		t.Fatalf("OAuth 回调应复用已绑定账号并清理站外跳转: %+v", cbRes)
	}
	// 同一个 state 不得重复使用
	if _, err := auth.CompleteGitHubOAuthCallback(ctx, origin, "oauth-code-9", authz.State); err == nil {
		t.Fatal("OAuth state 应一次性消费，禁止重放")
	}

	// 3. 清除 Secret 切回 Device Flow
	clearedCfg, err := auth.UpdateGitHubAdminConfig(ctx, GitHubConfigUpdate{
		Enabled:           true,
		ClientID:          DefaultGitHubClientID,
		ClearClientSecret: true,
	}, origin)
	if err != nil || clearedCfg.Mode != "device_flow" || clearedCfg.HasClientSecret {
		t.Fatalf("清除 Client Secret 后应切回 device_flow，got (%+v, %v)", clearedCfg, err)
	}
}
