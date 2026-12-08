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

	cbRes, err := auth.CompleteGitHubOAuthCallback(ctx, origin, "oauth-code-9", authz.State, 0)
	if err != nil {
		t.Fatalf("OAuth 回调兑换失败: %v", err)
	}
	if cbRes.RedirectPath != "/dashboard" || cbRes.Login.User.ID != p3.Login.User.ID {
		t.Fatalf("OAuth 回调应复用已绑定账号并清理站外跳转: %+v", cbRes)
	}
	// 同一个 state 不得重复使用
	if _, err := auth.CompleteGitHubOAuthCallback(ctx, origin, "oauth-code-9", authz.State, 0); err == nil {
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

func TestBidirectionalBindingEmailAndGitHub(t *testing.T) {
	ctx := context.Background()
	var currentGHID atomic.Int64
	var currentGHLogin atomic.Value
	var currentGHEmail atomic.Value
	var currentGHEmailVerified atomic.Bool
	currentGHID.Store(1001)
	currentGHLogin.Store("alice-gh")
	currentGHEmail.Store("")
	currentGHEmailVerified.Store(false)

	mockGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "dev-bind-1",
				"user_code":        "BIND-1234",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         1,
			})
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_tok"})
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    currentGHID.Load(),
				"login": currentGHLogin.Load().(string),
				"name":  "GH User",
			})
		case "/user/emails":
			em := currentGHEmail.Load().(string)
			if em == "" {
				_ = json.NewEncoder(w).Encode([]any{})
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"email": em, "primary": true, "verified": currentGHEmailVerified.Load()},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGH.Close()

	auth, sender, _ := setupAuthTestEnv(t, NewGitHubClient(mockGH.URL, mockGH.URL))
	origin := "http://127.0.0.1:8080"
	if _, err := auth.UpdateGitHubAdminConfig(ctx, GitHubConfigUpdate{
		Enabled:  true,
		ClientID: DefaultGitHubClientID,
	}, origin); err != nil {
		t.Fatalf("启用 GitHub 登录失败: %v", err)
	}

	// 1. 邮箱注册用户 Alice 与 Bob
	_ = auth.SendEmailCode(ctx, "alice@example.com")
	alice, err := auth.Register(ctx, RegisterInput{
		Username: "alice", Email: "alice@example.com", Password: "password1", EmailCode: sender.lastCode,
	})
	if err != nil {
		t.Fatalf("注册 alice 失败: %v", err)
	}
	if !alice.User.EmailBound || !alice.User.HasPassword || alice.User.GitHub != nil {
		t.Fatalf("邮箱注册用户初始绑定状态异常: %+v", alice.User)
	}

	_ = auth.SendEmailCode(ctx, "bob@example.com")
	bob, err := auth.Register(ctx, RegisterInput{
		Username: "bob", Email: "bob@example.com", Password: "password1", EmailCode: sender.lastCode,
	})
	if err != nil {
		t.Fatalf("注册 bob 失败: %v", err)
	}

	// 2. Alice 通过 Device Flow 绑定 GitHub
	devStart, err := auth.StartBindGitHubDeviceFlow(ctx, alice.User.ID)
	if err != nil || devStart.UserCode != "BIND-1234" {
		t.Fatalf("发起设备流绑定失败: (%+v, %v)", devStart, err)
	}
	bindPoll, err := auth.PollBindGitHubDeviceFlow(ctx, alice.User.ID, devStart.DeviceCode)
	if err != nil || bindPoll.Status != "authorized" || bindPoll.User == nil || bindPoll.User.GitHub == nil || bindPoll.User.GitHub.Login != "alice-gh" {
		t.Fatalf("设备流绑定结果异常: (%+v, %v)", bindPoll, err)
	}

	// 绑定后可直接用 GitHub 登录同一本地账号
	ghLoginStart, _ := auth.StartGitHubDeviceFlow(ctx)
	ghLoginPoll, err := auth.PollGitHubDeviceFlow(ctx, ghLoginStart.DeviceCode)
	if err != nil || ghLoginPoll.Login == nil || ghLoginPoll.Login.User.ID != alice.User.ID {
		t.Fatalf("已绑定用户通过 GitHub 登录应落入原账号，got (%+v, %v)", ghLoginPoll, err)
	}

	// Bob 不可绑定已被 Alice 占用的同一 GitHub 账号
	bobStart, _ := auth.StartBindGitHubDeviceFlow(ctx, bob.User.ID)
	if _, err := auth.PollBindGitHubDeviceFlow(ctx, bob.User.ID, bobStart.DeviceCode); err == nil {
		t.Fatal("不应允许将已被他人绑定的 GitHub 账号绑定到第二个用户")
	} else {
		var inputErr *InputError
		if !errors.As(err, &inputErr) || inputErr.Status != 409 {
			t.Fatalf("冲突绑定应返回 409，got %v", err)
		}
	}

	// Alice 解绑 GitHub 后，切换 Web OAuth 重新绑定（含防 CSRF 校验）
	unbound, err := auth.UnbindGitHub(ctx, alice.User.ID)
	if err != nil || unbound.GitHub != nil {
		t.Fatalf("Alice 已有邮箱与密码，应允许解绑 GitHub: (%+v, %v)", unbound, err)
	}

	sec := "oauth-secret"
	_, _ = auth.UpdateGitHubAdminConfig(ctx, GitHubConfigUpdate{
		Enabled: true, ClientID: DefaultGitHubClientID, ClientSecret: &sec,
	}, origin)
	bindAuthz, err := auth.StartBindGitHubOAuthAuthorize(ctx, alice.User.ID, origin, "/settings")
	if err != nil {
		t.Fatalf("发起 Web OAuth 绑定失败: %v", err)
	}
	// 未登录或他人会话兑换绑定 state 必须被拒绝
	if _, err := auth.CompleteGitHubOAuthCallback(ctx, origin, "code-1", bindAuthz.State, bob.User.ID); err == nil {
		t.Fatal("非发起绑定的用户不应能兑换绑定 state")
	} else {
		var inputErr *InputError
		if !errors.As(err, &inputErr) || inputErr.Status != 403 {
			t.Fatalf("绑定 CSRF 校验应返回 403，got %v", err)
		}
	}
	bindAuthz2, _ := auth.StartBindGitHubOAuthAuthorize(ctx, alice.User.ID, origin, "/settings")
	cbBind, err := auth.CompleteGitHubOAuthCallback(ctx, origin, "code-2", bindAuthz2.State, alice.User.ID)
	if err != nil || cbBind.Action != "bind" || cbBind.RedirectPath != "/settings" || cbBind.Login.User.GitHub == nil {
		t.Fatalf("Web OAuth 绑定结果异常: (%+v, %v)", cbBind, err)
	}

	// 验证同邮箱已有不同 GitHub 身份时拒绝自动覆盖/登录
	currentGHID.Store(2002)
	currentGHLogin.Store("other-gh")
	currentGHEmail.Store("alice@example.com")
	currentGHEmailVerified.Store(true)
	loginAuthz, _ := auth.StartGitHubOAuthAuthorize(ctx, origin, "/dashboard")
	if _, err := auth.CompleteGitHubOAuthCallback(ctx, origin, "code-3", loginAuthz.State, 0); err == nil {
		t.Fatal("邮箱匹配的账号已绑定其他 GitHub 身份时应拒绝登录")
	} else {
		var inputErr *InputError
		if !errors.As(err, &inputErr) || inputErr.Status != 409 {
			t.Fatalf("期望 409 冲突错误，got %v", err)
		}
	}

	// 3. GitHub 注册用户（无真实邮箱与密码）绑定邮箱、设置密码与安全解绑 GitHub
	currentGHID.Store(3003)
	currentGHLogin.Store("ghonly")
	currentGHEmail.Store("")
	currentGHEmailVerified.Store(false)
	ghOnlyAuthz, _ := auth.StartGitHubOAuthAuthorize(ctx, origin, "/dashboard")
	ghOnlyLogin, err := auth.CompleteGitHubOAuthCallback(ctx, origin, "code-4", ghOnlyAuthz.State, 0)
	if err != nil {
		t.Fatalf("GitHub 新建账号登录失败: %v", err)
	}
	if ghOnlyLogin.Login.User.EmailBound || ghOnlyLogin.Login.User.HasPassword || ghOnlyLogin.Login.User.GitHub == nil {
		t.Fatalf("GitHub 新建无邮箱账号状态异常: %+v", ghOnlyLogin.Login.User)
	}

	// 未绑定真实邮箱和密码前禁止解绑 GitHub
	if _, err := auth.UnbindGitHub(ctx, ghOnlyLogin.Login.User.ID); err == nil {
		t.Fatal("未设置邮箱与密码前解绑 GitHub 应被拒绝")
	}

	// 不可绑定已被占用的邮箱
	if err := auth.SendBindEmailCode(ctx, ghOnlyLogin.Login.User.ID, "alice@example.com"); err == nil {
		t.Fatal("已占用邮箱应拒绝发送绑定验证码")
	}

	// 发送绑定验证码并绑定真实邮箱与初始密码
	if err := auth.SendBindEmailCode(ctx, ghOnlyLogin.Login.User.ID, "ghonly@example.com"); err != nil {
		t.Fatalf("发送绑定邮箱验证码失败: %v", err)
	}
	boundView, err := auth.BindEmail(ctx, ghOnlyLogin.Login.User.ID, ghOnlyLogin.Login.Token, BindEmailInput{
		Email:     "ghonly@example.com",
		EmailCode: sender.lastCode,
		Password:  "newpass123",
	})
	if err != nil || !boundView.EmailBound || !boundView.HasPassword || boundView.Email != "ghonly@example.com" {
		t.Fatalf("绑定邮箱与密码结果异常: (%+v, %v)", boundView, err)
	}

	// 绑定后可使用邮箱+密码登录，且允许安全解绑 GitHub
	emailLogin, err := auth.Login(ctx, "ghonly@example.com", "newpass123")
	if err != nil || emailLogin.User.ID != ghOnlyLogin.Login.User.ID {
		t.Fatalf("绑定邮箱与密码后登录失败: (%+v, %v)", emailLogin, err)
	}
	afterUnbind, err := auth.UnbindGitHub(ctx, ghOnlyLogin.Login.User.ID)
	if err != nil || afterUnbind.GitHub != nil || !afterUnbind.EmailBound || !afterUnbind.HasPassword {
		t.Fatalf("绑定邮箱密码后应允许解绑 GitHub: (%+v, %v)", afterUnbind, err)
	}
}

func TestBidirectionalBindingEdgeCases(t *testing.T) {
	ctx := context.Background()
	var currentGHID atomic.Int64
	var currentGHLogin atomic.Value
	currentGHID.Store(4001)
	currentGHLogin.Store("edge-gh-1")

	mockGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "dev-edge",
				"user_code":        "EDGE-0001",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         1,
			})
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_edge"})
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    currentGHID.Load(),
				"login": currentGHLogin.Load().(string),
				"name":  "Edge GH",
			})
		case "/user/emails":
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGH.Close()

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

	cipher, err := secret.NewAESGCMCipher("edge-auth-test-key")
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	sessions := NewRedisSessionStore(rdb)
	sender := &capturedCodeSender{}
	authenticator := NewAuthenticator(users, admin, sessions, sender, cipher, NewGitHubClient(mockGH.URL, mockGH.URL), time.Hour)

	origin := "http://127.0.0.1:8080"
	if _, err := authenticator.UpdateGitHubAdminConfig(ctx, GitHubConfigUpdate{
		Enabled:  true,
		ClientID: DefaultGitHubClientID,
	}, origin); err != nil {
		t.Fatalf("启用 GitHub 登录失败: %v", err)
	}

	// 1. 已有密码账号：绑定邮箱拒绝附带 password、拒绝占位邮箱与错误验证码，支持不改密码换绑邮箱
	_ = authenticator.SendEmailCode(ctx, "owner@example.com")
	owner, err := authenticator.Register(ctx, RegisterInput{
		Username: "edgeowner", Email: "owner@example.com", Password: "password123", EmailCode: sender.lastCode,
	})
	if err != nil {
		t.Fatalf("注册 owner 失败: %v", err)
	}

	// 绑定 GitHub 后重复发起 StartBind* 应返回 409
	devStart, err := authenticator.StartBindGitHubDeviceFlow(ctx, owner.User.ID)
	if err != nil {
		t.Fatalf("发起设备流绑定失败: %v", err)
	}
	if _, err := authenticator.PollBindGitHubDeviceFlow(ctx, owner.User.ID, devStart.DeviceCode); err != nil {
		t.Fatalf("完成设备流绑定失败: %v", err)
	}
	if _, err := authenticator.StartBindGitHubDeviceFlow(ctx, owner.User.ID); err == nil {
		t.Fatal("已绑定 GitHub 时 StartBindGitHubDeviceFlow 应返回 409")
	} else {
		var inputErr *InputError
		if !errors.As(err, &inputErr) || inputErr.Status != 409 {
			t.Fatalf("期望 409，got %v", err)
		}
	}
	sec := "edge-secret"
	_, _ = authenticator.UpdateGitHubAdminConfig(ctx, GitHubConfigUpdate{
		Enabled: true, ClientID: DefaultGitHubClientID, ClientSecret: &sec,
	}, origin)
	if _, err := authenticator.StartBindGitHubOAuthAuthorize(ctx, owner.User.ID, origin, "/settings"); err == nil {
		t.Fatal("已绑定 GitHub 时 StartBindGitHubOAuthAuthorize 应返回 409")
	} else {
		var inputErr *InputError
		if !errors.As(err, &inputErr) || inputErr.Status != 409 {
			t.Fatalf("期望 409，got %v", err)
		}
	}

	// 占位邮箱与错误验证码拒绝
	for _, placeholder := range []string{"gh@users.noreply.github.com", "mig@migrated.transcraft.local"} {
		if _, err := authenticator.BindEmail(ctx, owner.User.ID, owner.Token, BindEmailInput{
			Email: placeholder, EmailCode: "123456",
		}); err == nil {
			t.Fatalf("BindEmail 应拒绝占位邮箱 %s", placeholder)
		}
	}
	_ = authenticator.SendBindEmailCode(ctx, owner.User.ID, "owner2@example.com")
	if _, err := authenticator.BindEmail(ctx, owner.User.ID, owner.Token, BindEmailInput{
		Email: "owner2@example.com", EmailCode: "000000",
	}); err == nil {
		t.Fatal("错误验证码应拒绝绑定邮箱")
	}
	if _, err := authenticator.BindEmail(ctx, owner.User.ID, owner.Token, BindEmailInput{
		Email: "owner2@example.com", EmailCode: sender.lastCode, Password: "anotherpass",
	}); err == nil {
		t.Fatal("已有密码账号 BindEmail 传 password 应被拒绝")
	} else {
		var inputErr *InputError
		if !errors.As(err, &inputErr) || inputErr.Status != 400 {
			t.Fatalf("期望 400，got %v", err)
		}
	}
	changed, err := authenticator.BindEmail(ctx, owner.User.ID, owner.Token, BindEmailInput{
		Email: "owner2@example.com", EmailCode: sender.lastCode,
	})
	if err != nil || changed.Email != "owner2@example.com" || !changed.HasPassword {
		t.Fatalf("不修改密码换绑邮箱失败: (%+v, %v)", changed, err)
	}
	if _, err := authenticator.Login(ctx, "owner2@example.com", "password123"); err != nil {
		t.Fatalf("换绑邮箱后原密码登录失败: %v", err)
	}

	// 2. 无密码 GitHub 用户设置初始密码会吊销其他会话
	currentGHID.Store(4003)
	currentGHLogin.Store("edge-gh-sess")
	authz1, _ := authenticator.StartGitHubOAuthAuthorize(ctx, origin, "/dashboard")
	sess1, err := authenticator.CompleteGitHubOAuthCallback(ctx, origin, "code-s1", authz1.State, 0)
	if err != nil {
		t.Fatalf("GitHub 首次登录失败: %v", err)
	}
	authz2, _ := authenticator.StartGitHubOAuthAuthorize(ctx, origin, "/dashboard")
	sess2, err := authenticator.CompleteGitHubOAuthCallback(ctx, origin, "code-s2", authz2.State, 0)
	if err != nil {
		t.Fatalf("GitHub 第二次登录失败: %v", err)
	}
	if err := authenticator.SendBindEmailCode(ctx, sess1.Login.User.ID, "ghsess@example.com"); err != nil {
		t.Fatalf("发送绑定验证码失败: %v", err)
	}
	if _, err := authenticator.BindEmail(ctx, sess1.Login.User.ID, sess1.Login.Token, BindEmailInput{
		Email: "ghsess@example.com", EmailCode: sender.lastCode, Password: "initpass1",
	}); err != nil {
		t.Fatalf("绑定邮箱与初始密码失败: %v", err)
	}
	if _, err := authenticator.ResolveSession(ctx, sess1.Login.Token); err != nil {
		t.Fatalf("当前会话应保留有效: %v", err)
	}
	if _, err := authenticator.ResolveSession(ctx, sess2.Login.Token); err == nil {
		t.Fatal("设置初始密码后其他历史会话应被吊销")
	}

	// 3. 无密码 GitHub 用户通过 ChangePassword(old="", new) 设置密码后，若仍未绑定真实邮箱仍禁止解绑 GitHub
	currentGHID.Store(4002)
	currentGHLogin.Store("edge-gh-2")
	authz3, _ := authenticator.StartGitHubOAuthAuthorize(ctx, origin, "/dashboard")
	noMailUser, err := authenticator.CompleteGitHubOAuthCallback(ctx, origin, "code-nm", authz3.State, 0)
	if err != nil {
		t.Fatalf("GitHub 无邮箱账号登录失败: %v", err)
	}
	if err := authenticator.ChangePassword(ctx, noMailUser.Login.User.ID, noMailUser.Login.Token, "", "passonly1"); err != nil {
		t.Fatalf("无密码用户首次设置密码失败: %v", err)
	}
	if _, err := authenticator.UnbindGitHub(ctx, noMailUser.Login.User.ID); err == nil {
		t.Fatal("仅有密码但邮箱仍是占位地址时仍应禁止解绑 GitHub")
	}
	_ = authenticator.SendBindEmailCode(ctx, noMailUser.Login.User.ID, "nomailbound@example.com")
	if _, err := authenticator.BindEmail(ctx, noMailUser.Login.User.ID, noMailUser.Login.Token, BindEmailInput{
		Email: "nomailbound@example.com", EmailCode: sender.lastCode,
	}); err != nil {
		t.Fatalf("后补绑定真实邮箱失败: %v", err)
	}
	if afterUnbind, err := authenticator.UnbindGitHub(ctx, noMailUser.Login.User.ID); err != nil || afterUnbind.GitHub != nil {
		t.Fatalf("补全邮箱与密码后应允许解绑 GitHub: (%+v, %v)", afterUnbind, err)
	}

	// 4. 非 JSON 或非法 purpose 的 OAuth state 必须被拒绝
	_ = sessions.SaveOAuthState(ctx, "raw-state", "/dashboard", 5*time.Minute)
	if _, err := authenticator.CompleteGitHubOAuthCallback(ctx, origin, "c", "raw-state", 0); err == nil {
		t.Fatal("非 JSON 的 OAuth state 应被拒绝")
	}
	_ = sessions.SaveOAuthState(ctx, "bad-purpose", `{"purpose":"reset","redirectPath":"/settings"}`, 5*time.Minute)
	if _, err := authenticator.CompleteGitHubOAuthCallback(ctx, origin, "c", "bad-purpose", 0); err == nil {
		t.Fatal("不支持的 OAuth state purpose 应被拒绝")
	}
}

func TestGitHubAvatarResolutionAndSync(t *testing.T) {
	ctx := context.Background()
	var currentAvatar atomic.Value
	currentAvatar.Store("https://avatars.example.com/u/7001?v=1")

	mockGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "dev-avatar",
				"user_code":        "AVTR-0001",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         1,
			})
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_avatar"})
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         7001,
				"login":      "avatar-octo",
				"name":       "Avatar Octo",
				"avatar_url": currentAvatar.Load().(string),
			})
		case "/user/emails":
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGH.Close()

	authSvc, sender, _ := setupAuthTestEnv(t, NewGitHubClient(mockGH.URL, mockGH.URL))
	users := authSvc.users
	origin := "http://127.0.0.1:8080"
	if _, err := authSvc.UpdateGitHubAdminConfig(ctx, GitHubConfigUpdate{
		Enabled:  true,
		ClientID: DefaultGitHubClientID,
	}, origin); err != nil {
		t.Fatalf("启用 GitHub 登录失败: %v", err)
	}

	// 1. 邮箱注册且未设置头像的用户绑定 GitHub 后，UserView 与 GitHubBindingView 均应带出 GitHub 头像
	_ = authSvc.SendEmailCode(ctx, "gugle@example.com")
	reg, err := authSvc.Register(ctx, RegisterInput{
		Username: "gugle", Email: "gugle@example.com", Password: "password1", EmailCode: sender.lastCode,
	})
	if err != nil {
		t.Fatalf("注册 gugle 失败: %v", err)
	}
	devStart, err := authSvc.StartBindGitHubDeviceFlow(ctx, reg.User.ID)
	if err != nil {
		t.Fatalf("启动设备绑定失败: %v", err)
	}
	bound, err := authSvc.PollBindGitHubDeviceFlow(ctx, reg.User.ID, devStart.DeviceCode)
	if err != nil || bound.User == nil || bound.User.GitHub == nil {
		t.Fatalf("设备绑定失败: (%+v, %v)", bound, err)
	}
	if bound.User.AvatarURL != "https://avatars.example.com/u/7001?v=1" ||
		bound.User.GitHub.AvatarURL != "https://avatars.example.com/u/7001?v=1" {
		t.Fatalf("绑定后未返回 GitHub 头像: %+v", bound.User)
	}

	// 2. GitHub 头像变更后再次登录，应自动刷新绑定记录中的外部头像
	currentAvatar.Store("https://avatars.example.com/u/7001?v=2")
	loginStart, _ := authSvc.StartGitHubDeviceFlow(ctx)
	relogin, err := authSvc.PollGitHubDeviceFlow(ctx, loginStart.DeviceCode)
	if err != nil || relogin.Login == nil {
		t.Fatalf("GitHub 重新登录失败: (%+v, %v)", relogin, err)
	}
	if relogin.Login.User.AvatarURL != "https://avatars.example.com/u/7001?v=2" ||
		relogin.Login.User.GitHub.AvatarURL != "https://avatars.example.com/u/7001?v=2" {
		t.Fatalf("重新登录后未同步刷新 GitHub 头像: %+v", relogin.Login.User)
	}

	// 3. 历史绑定记录无 ExternalAvatarURL 时，BuildUserView 与 BuildUserViews 均应回退至 GitHub 官方 ID 头像地址
	legacyUser := &model.User{Username: "legacy-gh", Email: "legacy@example.com", PasswordHash: "h", DisplayName: "Legacy"}
	if err := users.CreateWithIdentity(ctx, legacyUser, &model.UserIdentity{
		Provider:      "github",
		ExternalID:    "8088",
		ExternalLogin: "legacy-octo",
	}); err != nil {
		t.Fatalf("创建旧版绑定用户失败: %v", err)
	}
	legacyView, err := authSvc.BuildUserView(ctx, legacyUser)
	if err != nil || legacyView.AvatarURL != "https://avatars.githubusercontent.com/u/8088" || legacyView.GitHub == nil || legacyView.GitHub.AvatarURL != "https://avatars.githubusercontent.com/u/8088" {
		t.Fatalf("旧版绑定记录 BuildUserView 回退异常: (%+v, %v)", legacyView, err)
	}
	allViews, err := authSvc.BuildUserViews(ctx, []model.User{*legacyUser})
	if err != nil || len(allViews) != 1 || allViews[0].AvatarURL != "https://avatars.githubusercontent.com/u/8088" {
		t.Fatalf("旧版绑定记录 BuildUserViews 回退异常: (%+v, %v)", allViews, err)
	}

	// 4. 若用户主动设置自定义头像，自定义头像优先于 GitHub 头像；解绑 GitHub 后无自定义头像应回落为空
	if _, err := users.UpdateProfile(ctx, legacyUser.ID, store.ProfilePatch{
		DisplayName:        legacyUser.DisplayName,
		AvatarURL:          "https://cdn.example.com/custom.png",
		PrimaryLanguage:    "zh_cn",
		SecondaryLanguages: []string{},
	}); err != nil {
		t.Fatalf("设置自定义头像失败: %v", err)
	}
	updatedLegacy, err := users.FindByID(ctx, legacyUser.ID)
	if err != nil {
		t.Fatalf("读取更新后用户失败: %v", err)
	}
	customView, err := authSvc.BuildUserView(ctx, updatedLegacy)
	if err != nil || customView.AvatarURL != "https://cdn.example.com/custom.png" || customView.GitHub.AvatarURL != "https://avatars.githubusercontent.com/u/8088" {
		t.Fatalf("自定义头像覆盖逻辑异常: (%+v, %v)", customView, err)
	}
	unboundView, err := authSvc.UnbindGitHub(ctx, reg.User.ID)
	if err != nil || unboundView.GitHub != nil || unboundView.AvatarURL != "" {
		t.Fatalf("无自定义头像的用户解绑 GitHub 后头像应清空: (%+v, %v)", unboundView, err)
	}
}

func setupAuthTestWithUsers(t *testing.T, gh GitHubClient) (*Authenticator, store.UserStore, store.AdminStore, *capturedCodeSender) {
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

	cipher, err := secret.NewAESGCMCipher("auth-extra-test-key")
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	sessions := NewRedisSessionStore(rdb)
	sender := &capturedCodeSender{}
	authSvc := NewAuthenticator(users, admin, sessions, sender, cipher, gh, time.Hour)
	return authSvc, users, admin, sender
}

func TestPasswordResetAndMigratedPasswordSetup(t *testing.T) {
	ctx := context.Background()
	authSvc, users, _, sender := setupAuthTestWithUsers(t, NewGitHubClient("", ""))

	// 1. 先注册一个常规账号并登录取得会话令牌
	if err := authSvc.SendEmailCode(ctx, "alice@example.com"); err != nil {
		t.Fatalf("发送注册验证码失败: %v", err)
	}
	aliceRes, err := authSvc.Register(ctx, RegisterInput{
		Username: "alice", Email: "alice@example.com", Password: "oldpass123", EmailCode: sender.lastCode,
	})
	if err != nil {
		t.Fatalf("注册 alice 失败: %v", err)
	}

	// 2. 创建一个从 Weblate 迁移而来、PasswordHash 为空的账号，以及一个占位邮箱账号
	migrated := &model.User{
		Username:     "migrated_u",
		Email:        "migrated@example.com",
		PasswordHash: "",
		DisplayName:  "Migrated User",
		Role:         "user",
	}
	if err := users.Create(ctx, migrated); err != nil {
		t.Fatalf("创建迁移用户失败: %v", err)
	}
	if _, err := authSvc.Login(ctx, "migrated_u", "any-pass"); err == nil {
		t.Fatal("未设置密码的迁移账号使用密码登录应失败")
	}

	// 3. 占位邮箱拒绝发送重置验证码或重置密码
	if err := authSvc.SendPasswordResetCode(ctx, "123+bot@users.noreply.github.com"); err == nil {
		t.Fatal("GitHub 占位邮箱应被拒绝发送重置验证码")
	}
	if err := authSvc.SendPasswordResetCode(ctx, "ghost@migrated.transcraft.local"); err == nil {
		t.Fatal("迁移占位邮箱应被拒绝发送重置验证码")
	}

	// 4. 迁移用户通过邮箱验证码首次设置密码
	if err := authSvc.SendPasswordResetCode(ctx, "migrated@example.com"); err != nil {
		t.Fatalf("发送迁移账号设密验证码失败: %v", err)
	}
	if err := authSvc.ResetPassword(ctx, ResetPasswordInput{
		Email:       "migrated@example.com",
		EmailCode:   "000000",
		NewPassword: "newpass789",
	}); err == nil {
		t.Fatal("错误验证码不应完成重置")
	}
	if err := authSvc.ResetPassword(ctx, ResetPasswordInput{
		Email:       "migrated@example.com",
		EmailCode:   sender.lastCode,
		NewPassword: "newpass789",
	}); err != nil {
		t.Fatalf("迁移用户设置密码失败: %v", err)
	}
	migratedLogin, err := authSvc.Login(ctx, "migrated@example.com", "newpass789")
	if err != nil || !migratedLogin.User.HasPassword {
		t.Fatalf("设置密码后应可直接邮箱登录且 HasPassword=true: (%+v, %v)", migratedLogin, err)
	}

	// 5. 常规用户重置密码后应吊销已有会话并废止旧密码
	if err := authSvc.SendPasswordResetCode(ctx, "alice@example.com"); err != nil {
		t.Fatalf("发送重置验证码失败: %v", err)
	}
	if err := authSvc.ResetPassword(ctx, ResetPasswordInput{
		Email:       "alice@example.com",
		EmailCode:   sender.lastCode,
		NewPassword: "aliceNewPass!",
	}); err != nil {
		t.Fatalf("alice 重置密码失败: %v", err)
	}
	if _, err := authSvc.ResolveSession(ctx, aliceRes.Token); err == nil {
		t.Fatal("重置密码后旧会话令牌应被立即吊销")
	}
	if _, err := authSvc.Login(ctx, "alice", "oldpass123"); err == nil {
		t.Fatal("重置密码后旧密码应失效")
	}
	if _, err := authSvc.Login(ctx, "alice", "aliceNewPass!"); err != nil {
		t.Fatalf("重置密码后新密码登录失败: %v", err)
	}

	// 6. 禁用及归档账号均不允许重置密码
	if _, err := users.SetDisabled(ctx, "migrated_u", true); err != nil {
		t.Fatalf("禁用 migrated_u 失败: %v", err)
	}
	if err := authSvc.SendPasswordResetCode(ctx, "migrated@example.com"); err == nil {
		t.Fatal("已禁用用户不应收到重置验证码")
	}
	if _, err := users.SetDisabled(ctx, "migrated_u", false); err != nil {
		t.Fatalf("启用 migrated_u 失败: %v", err)
	}
	if _, err := users.SetArchived(ctx, "migrated_u", true); err != nil {
		t.Fatalf("归档 migrated_u 失败: %v", err)
	}
	if err := authSvc.SendPasswordResetCode(ctx, "migrated@example.com"); err == nil {
		t.Fatal("已归档用户不应收到重置验证码")
	}
}

func TestGitHubInviteEnforcementAndAccountStatusGuards(t *testing.T) {
	ctx := context.Background()
	var ghUserID atomic.Int64
	var ghLogin atomic.Value
	var ghEmail atomic.Value
	ghUserID.Store(1001)
	ghLogin.Store("firstocto")
	ghEmail.Store("firstocto@example.com")

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "dev-invite-1",
				"user_code":        "INV-1111",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         1,
			})
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-test"})
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         ghUserID.Load(),
				"login":      ghLogin.Load().(string),
				"name":       ghLogin.Load().(string),
				"email":      ghEmail.Load().(string),
				"avatar_url": "https://avatars.example.com/u/test",
			})
		case "/user/emails":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"email": ghEmail.Load().(string), "primary": true, "verified": true},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	authSvc, users, admin, sender := setupAuthTestWithUsers(t, NewGitHubClient(mockServer.URL, mockServer.URL))
	if err := authSvc.SetRegisterInviteRequired(ctx, true); err != nil {
		t.Fatalf("开启邀请码失败: %v", err)
	}
	if _, err := authSvc.UpdateGitHubAdminConfig(ctx, GitHubConfigUpdate{
		Enabled:  true,
		ClientID: DefaultGitHubClientID,
	}, "http://127.0.0.1:8080"); err != nil {
		t.Fatalf("启用 GitHub 登录失败: %v", err)
	}

	// 1. 库中零用户时，首位用户经 GitHub Device Flow 登录即使开启邀请码也免填且成为 owner
	start1, err := authSvc.StartGitHubDeviceFlow(ctx)
	if err != nil {
		t.Fatalf("启动首个 Device Flow 失败: %v", err)
	}
	poll1, err := authSvc.PollGitHubDeviceFlow(ctx, start1.DeviceCode)
	if err != nil || poll1.Status != "authorized" || poll1.Login == nil || poll1.Login.User.Role != "owner" {
		t.Fatalf("首位用户应直接授权成为 owner: (%+v, %v)", poll1, err)
	}

	// 2. 开启邀请码且已有用户时，新 GitHub 账号 Device Flow 不得绕过邀请码直接建号
	ghUserID.Store(2002)
	ghLogin.Store("newocto")
	ghEmail.Store("newocto@example.com")
	start2, _ := authSvc.StartGitHubDeviceFlow(ctx)
	poll2, err := authSvc.PollGitHubDeviceFlow(ctx, start2.DeviceCode)
	if err != nil || poll2.Status != "invite_required" || poll2.InviteToken == "" || poll2.GitHubLogin != "newocto" {
		t.Fatalf("新用户 Device Flow 应要求邀请码: (%+v, %v)", poll2, err)
	}
	if _, err := users.FindByUsername(ctx, "newocto"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("尚未提交邀请码时不得提前创建账号，got %v", err)
	}

	// 错误邀请码超过 5 次后该 inviteToken 应作废
	if err := admin.CreateInvite(ctx, &model.InviteCode{Code: "VALID-GH-INV", CreatedBy: poll1.Login.User.ID}); err != nil {
		t.Fatalf("创建邀请码失败: %v", err)
	}
	for i := 0; i < 5; i++ {
		if _, err := authSvc.CompleteGitHubSignup(ctx, poll2.InviteToken, "WRONG-CODE"); err == nil {
			t.Fatalf("第 %d 次错误邀请码不应成功", i+1)
		}
	}
	if _, err := authSvc.CompleteGitHubSignup(ctx, poll2.InviteToken, "VALID-GH-INV"); err == nil {
		t.Fatal("错误次数耗尽后即使传入正确邀请码也应拒绝")
	}

	// 3. Web OAuth 同样受邀拦截，并验证用正确邀请码成功完成注册建号
	if _, err := authSvc.UpdateGitHubAdminConfig(ctx, GitHubConfigUpdate{
		Enabled:      true,
		ClientID:     DefaultGitHubClientID,
		ClientSecret: ptrString("sec-value"),
	}, "http://127.0.0.1:8080"); err != nil {
		t.Fatalf("切换至 Web OAuth 失败: %v", err)
	}
	const testOrigin = "http://127.0.0.1:8080"
	authz, err := authSvc.StartGitHubOAuthAuthorize(ctx, testOrigin, "/projects")
	if err != nil {
		t.Fatalf("发起 Web OAuth 失败: %v", err)
	}
	cbRes, err := authSvc.CompleteGitHubOAuthCallback(ctx, testOrigin, "code-1", authz.State, 0)
	if err != nil || cbRes.Action != "invite_required" || cbRes.InviteToken == "" || cbRes.RedirectPath != "/projects" {
		t.Fatalf("新用户 Web OAuth 应要求邀请码: (%+v, %v)", cbRes, err)
	}
	completed, err := authSvc.CompleteGitHubSignup(ctx, cbRes.InviteToken, "VALID-GH-INV")
	if err != nil || completed.User.Username != "newocto" {
		t.Fatalf("凭有效邀请码完成 GitHub 注册失败: (%+v, %v)", completed, err)
	}
	if _, err := authSvc.ResolveSession(ctx, completed.Token); err != nil {
		t.Fatalf("GitHub 完成注册签发的会话应有效: %v", err)
	}

	// 4. 已有已验证邮箱用户通过 GitHub 登录无需邀请码直接关联登录
	_ = authSvc.SendEmailCode(ctx, "boundmail@example.com")
	if _, err := authSvc.Register(ctx, RegisterInput{
		Username: "boundmail", Email: "boundmail@example.com", Password: "password123", EmailCode: sender.lastCode,
		InviteCode: func() string {
			_ = admin.CreateInvite(ctx, &model.InviteCode{Code: "MAIL-INV", CreatedBy: poll1.Login.User.ID})
			return "MAIL-INV"
		}(),
	}); err != nil {
		t.Fatalf("注册 boundmail 失败: %v", err)
	}
	ghUserID.Store(3003)
	ghLogin.Store("boundmail_gh")
	ghEmail.Store("boundmail@example.com")
	authzExistingEmail, _ := authSvc.StartGitHubOAuthAuthorize(ctx, testOrigin, "/dashboard")
	cbEmail, err := authSvc.CompleteGitHubOAuthCallback(ctx, testOrigin, "code-2", authzExistingEmail.State, 0)
	if err != nil || cbEmail.Action != "login" || cbEmail.Login.User.Username != "boundmail" {
		t.Fatalf("已有已验证邮箱账号应免邀请码直接绑定登录: (%+v, %v)", cbEmail, err)
	}

	// 5. 禁用与归档账号应阻断会话解析与 GitHub 登录
	ghUserID.Store(2002)
	ghLogin.Store("newocto")
	ghEmail.Store("newocto@example.com")
	if _, err := users.SetDisabled(ctx, "newocto", true); err != nil {
		t.Fatalf("禁用 newocto 失败: %v", err)
	}
	if _, err := authSvc.ResolveSession(ctx, completed.Token); !errors.Is(err, ErrAccountDisabled) {
		t.Fatalf("已禁用用户在吊销前解析会话期望 ErrAccountDisabled，got %v", err)
	}
	if err := authSvc.RevokeUserSessions(ctx, completed.User.ID); err != nil {
		t.Fatalf("吊销会话失败: %v", err)
	}
	if _, err := authSvc.ResolveSession(ctx, completed.Token); err == nil {
		t.Fatal("吊销会话后历史会话应失效")
	}
	authzDisabled, _ := authSvc.StartGitHubOAuthAuthorize(ctx, testOrigin, "/dashboard")
	var disabledErr *InputError
	_, dErr := authSvc.CompleteGitHubOAuthCallback(ctx, testOrigin, "code-3", authzDisabled.State, 0)
	if !errors.As(dErr, &disabledErr) || disabledErr.Status != 403 {
		t.Fatalf("已禁用用户通过 GitHub 登录期望 403 InputError，got %v", dErr)
	}

	if _, err := users.SetArchived(ctx, "newocto", true); err != nil {
		t.Fatalf("归档 newocto 失败: %v", err)
	}
	authzArchived, _ := authSvc.StartGitHubOAuthAuthorize(ctx, testOrigin, "/dashboard")
	var archivedErr *InputError
	_, aErr := authSvc.CompleteGitHubOAuthCallback(ctx, testOrigin, "code-4", authzArchived.State, 0)
	if !errors.As(aErr, &archivedErr) || archivedErr.Status != 403 || archivedErr.Message == disabledErr.Message {
		t.Fatalf("已归档用户通过 GitHub 登录期望独立 403 InputError，got %v", aErr)
	}
}

func ptrString(s string) *string {
	return &s
}



