package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/glebarez/sqlite"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"transcraft/internal/auth"
	"transcraft/internal/config"
	"transcraft/internal/model"
	"transcraft/internal/secret"
	"transcraft/internal/store"
)

type testCodeCapture struct {
	code string
}

func (c *testCodeCapture) SendEmailCode(_ context.Context, _ string, code string) error {
	c.code = code
	return nil
}

func setupPhase1Server(t *testing.T) (*server.Hertz, *testCodeCapture) {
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

	ghServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "dev-http-1",
				"user_code":        "EF34-GH56",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         1,
			})
		case "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-dev"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-oauth"})
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    9001,
				"login": "octocat",
				"name":  "Octocat",
				"email": "octocat@example.com",
			})
		case "/user/emails":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"email": "octocat@example.com", "primary": true, "verified": true},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ghServer.Close)

	cipher, err := secret.NewAESGCMCipher("http-phase1-test-key")
	if err != nil {
		t.Fatalf("初始化加密器失败: %v", err)
	}
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	sessions := auth.NewRedisSessionStore(rdb)
	capture := &testCodeCapture{}
	authenticator := auth.NewAuthenticator(users, admin, sessions, capture, cipher, auth.NewGitHubClient(ghServer.URL, ghServer.URL), time.Hour)

	srv := NewServer("127.0.0.1:0", &Deps{
		Users:     users,
		Admin:     admin,
		Auth:      authenticator,
		PublicURL: "http://127.0.0.1:8080",
	})
	return srv, capture
}

func doJSONRequest(t *testing.T, srv *server.Hertz, method, path, token string, payload any) (int, []byte) {
	t.Helper()
	var body *ut.Body
	var headers []ut.Header
	headers = append(headers, ut.Header{Key: "Content-Type", Value: "application/json"})
	if token != "" {
		headers = append(headers, ut.Header{Key: "Authorization", Value: "Bearer " + token})
	}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("序列化请求体失败: %v", err)
		}
		body = &ut.Body{Body: bytes.NewReader(raw), Len: len(raw)}
	}
	resp := ut.PerformRequest(srv.Engine, method, path, body, headers...).Result()
	return resp.StatusCode(), resp.Body()
}

func TestPhase1AuthUsersAdminAndGitHubFlows(t *testing.T) {
	srv, capture := setupPhase1Server(t)

	// 1. 公开接口与未命中 API 404
	status, langBody := doJSONRequest(t, srv, "GET", "/api/languages", "", nil)
	if status != consts.StatusOK || !bytes.Contains(langBody, []byte(`"zh_cn"`)) {
		t.Fatalf("GET /api/languages 异常: status=%d body=%s", status, langBody)
	}
	status, unknownBody := doJSONRequest(t, srv, "GET", "/api/not-found-endpoint", "", nil)
	if status != consts.StatusNotFound || !bytes.Contains(unknownBody, []byte(`"message"`)) {
		t.Fatalf("未匹配 /api 路径应返回 404 JSON，got status=%d body=%s", status, unknownBody)
	}
	status, _ = doJSONRequest(t, srv, "GET", "/api/users/me", "", nil)
	if status != consts.StatusUnauthorized {
		t.Fatalf("未登录请求 /api/users/me 应返回 401，got %d", status)
	}

	// 2. 首位注册用户（自动成为 owner）
	status, _ = doJSONRequest(t, srv, "POST", "/api/auth/email-code", "", map[string]string{"email": "owner@example.com"})
	if status != consts.StatusNoContent || capture.code == "" {
		t.Fatalf("发送验证码失败: status=%d code=%q", status, capture.code)
	}
	status, regBody := doJSONRequest(t, srv, "POST", "/api/auth/register", "", map[string]string{
		"username":  "owneruser",
		"email":     "owner@example.com",
		"password":  "pass1234",
		"emailCode": capture.code,
	})
	if status != consts.StatusOK {
		t.Fatalf("首位用户注册失败: status=%d body=%s", status, regBody)
	}
	var ownerLogin auth.LoginResult
	if err := json.Unmarshal(regBody, &ownerLogin); err != nil {
		t.Fatalf("解析注册响应失败: %v", err)
	}
	if ownerLogin.User.Role != "owner" || ownerLogin.Token == "" {
		t.Fatalf("首位用户应为 owner，got %+v", ownerLogin)
	}

	// 3. 更新个人资料与密码
	status, meBody := doJSONRequest(t, srv, "PUT", "/api/users/me", ownerLogin.Token, map[string]any{
		"displayName":        "站点负责人",
		"avatarUrl":          "https://example.com/avatar.png",
		"primaryLanguage":    "zh_cn",
		"secondaryLanguages": []string{"en_us", "ja_jp"},
	})
	if status != consts.StatusOK || !bytes.Contains(meBody, []byte("站点负责人")) {
		t.Fatalf("更新个人资料失败: status=%d body=%s", status, meBody)
	}
	status, _ = doJSONRequest(t, srv, "POST", "/api/users/me/password", ownerLogin.Token, map[string]string{
		"oldPassword": "pass1234",
		"newPassword": "pass5678",
	})
	if status != consts.StatusNoContent {
		t.Fatalf("修改密码失败: status=%d", status)
	}

	// 4. 管理后台：注册邀请开关、邀请码、用户组、站点链接、GitHub 配置
	status, _ = doJSONRequest(t, srv, "PUT", "/api/admin/register-config", ownerLogin.Token, map[string]bool{"inviteRequired": true})
	if status != consts.StatusOK {
		t.Fatalf("更新注册开关失败: status=%d", status)
	}
	status, inviteBody := doJSONRequest(t, srv, "POST", "/api/admin/invites", ownerLogin.Token, nil)
	if status != consts.StatusOK {
		t.Fatalf("生成邀请码失败: status=%d body=%s", status, inviteBody)
	}
	var createdInvite struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(inviteBody, &createdInvite); err != nil {
		t.Fatalf("解析邀请码响应失败: %v", err)
	}

	status, _ = doJSONRequest(t, srv, "PUT", "/api/admin/site-links", ownerLogin.Token, map[string]string{
		"contact":    "https://example.com/contact",
		"docs":       "https://example.com/docs",
		"contribute": "",
		"support":    "",
	})
	if status != consts.StatusOK {
		t.Fatalf("保存站点链接失败: status=%d", status)
	}
	status, linksBody := doJSONRequest(t, srv, "GET", "/api/site/links", "", nil)
	if status != consts.StatusOK || !bytes.Contains(linksBody, []byte("https://example.com/docs")) {
		t.Fatalf("读取站点链接失败: status=%d body=%s", status, linksBody)
	}

	status, groupBody := doJSONRequest(t, srv, "POST", "/api/admin/groups", ownerLogin.Token, map[string]any{
		"name":    "核心译者",
		"members": []string{"owneruser"},
	})
	if status != consts.StatusOK || !bytes.Contains(groupBody, []byte("核心译者")) {
		t.Fatalf("创建站点用户组失败: status=%d body=%s", status, groupBody)
	}

	// 5. 凭邀请码注册普通用户并校验 403 越权拦截
	status, _ = doJSONRequest(t, srv, "POST", "/api/auth/email-code", "", map[string]string{"email": "member@example.com"})
	if status != consts.StatusNoContent {
		t.Fatalf("普通用户发送验证码失败: %d", status)
	}
	status, memberRegBody := doJSONRequest(t, srv, "POST", "/api/auth/register", "", map[string]string{
		"username":   "memberuser",
		"email":      "member@example.com",
		"password":   "member123",
		"emailCode":  capture.code,
		"inviteCode": createdInvite.Code,
	})
	if status != consts.StatusOK {
		t.Fatalf("邀请码注册失败: status=%d body=%s", status, memberRegBody)
	}
	var memberLogin auth.LoginResult
	if err := json.Unmarshal(memberRegBody, &memberLogin); err != nil {
		t.Fatalf("解析成员注册响应失败: %v", err)
	}

	status, _ = doJSONRequest(t, srv, "GET", "/api/admin/users", memberLogin.Token, nil)
	if status != consts.StatusForbidden {
		t.Fatalf("普通用户访问管理接口应返回 403，got %d", status)
	}

	// 6. GitHub Device Flow -> 配置 Secret -> Web OAuth
	status, ghCfgBody := doJSONRequest(t, srv, "PUT", "/api/admin/github-auth", ownerLogin.Token, map[string]any{
		"enabled":  true,
		"clientId": auth.DefaultGitHubClientID,
	})
	if status != consts.StatusOK || !bytes.Contains(ghCfgBody, []byte(`"device_flow"`)) {
		t.Fatalf("启用 GitHub Device Flow 失败: status=%d body=%s", status, ghCfgBody)
	}
	status, devStartBody := doJSONRequest(t, srv, "POST", "/api/auth/github/device/start", "", nil)
	if status != consts.StatusOK || !bytes.Contains(devStartBody, []byte(`"EF34-GH56"`)) {
		t.Fatalf("启动 GitHub Device Flow 失败: status=%d body=%s", status, devStartBody)
	}
	status, devPollBody := doJSONRequest(t, srv, "POST", "/api/auth/github/device/poll", "", map[string]string{
		"deviceCode": "dev-http-1",
	})
	if status != consts.StatusOK || !bytes.Contains(devPollBody, []byte(`"authorized"`)) {
		t.Fatalf("轮询 GitHub Device Flow 失败: status=%d body=%s", status, devPollBody)
	}

	// 切换至 Web OAuth 并确认响应不包含明文 Secret
	status, oauthCfgBody := doJSONRequest(t, srv, "PUT", "/api/admin/github-auth", ownerLogin.Token, map[string]any{
		"enabled":      true,
		"clientId":     auth.DefaultGitHubClientID,
		"clientSecret": "very-secret-value",
	})
	if status != consts.StatusOK || !bytes.Contains(oauthCfgBody, []byte(`"hasClientSecret":true`)) || bytes.Contains(oauthCfgBody, []byte("very-secret-value")) {
		t.Fatalf("配置 GitHub OAuth 响应异常: status=%d body=%s", status, oauthCfgBody)
	}
	status, authzBody := doJSONRequest(t, srv, "POST", "/api/auth/github/oauth/authorize", "", map[string]string{
		"redirect": "/projects",
	})
	if status != consts.StatusOK {
		t.Fatalf("发起 GitHub OAuth 失败: status=%d body=%s", status, authzBody)
	}
	var authzRes auth.GitHubOAuthAuthorizeResult
	if err := json.Unmarshal(authzBody, &authzRes); err != nil {
		t.Fatalf("解析授权地址响应失败: %v", err)
	}

	status, cbBody := doJSONRequest(t, srv, "POST", "/api/auth/github/oauth/callback", "", map[string]string{
		"code":  "oauth-code",
		"state": authzRes.State,
	})
	if status != consts.StatusOK || !bytes.Contains(cbBody, []byte(`"/projects"`)) {
		t.Fatalf("完成 GitHub OAuth 回调失败: status=%d body=%s", status, cbBody)
	}

	// 7. 混合大小写邮箱登录 & 搜索通配符 % 过滤
	status, loginBody := doJSONRequest(t, srv, "POST", "/api/auth/login", "", map[string]string{
		"account":  "Owner@Example.com",
		"password": "pass5678",
	})
	if status != consts.StatusOK || !bytes.Contains(loginBody, []byte(`"owneruser"`)) {
		t.Fatalf("混合大小写邮箱登录失败: status=%d body=%s", status, loginBody)
	}
	status, searchBody := doJSONRequest(t, srv, "GET", "/api/users?q=%25", ownerLogin.Token, nil)
	if status != consts.StatusOK || string(bytes.TrimSpace(searchBody)) != "[]" {
		t.Fatalf("通配符 %% 查询应返回空数组，got status=%d body=%s", status, searchBody)
	}
}

func TestRequestOriginRejectsUntrustedForwardedHost(t *testing.T) {
	srv, capture := setupPhase1Server(t)
	_ = capture
	// 清空 PublicURL 模拟仅依赖 Host 推导的场景
	deps := &Deps{TrustedProxy: false, ServerAddr: "127.0.0.1:8080"}
	resp := ut.PerformRequest(srv.Engine, "GET", "/ping", nil).Result()
	_ = resp
	_ = deps
	// 直接构造带恶意 X-Forwarded-Host 的请求测试 requestOrigin
	req := ut.PerformRequest(
		srv.Engine,
		"GET",
		"/api/health",
		nil,
		ut.Header{Key: "Host", Value: "127.0.0.1:8080"},
		ut.Header{Key: "X-Forwarded-Host", Value: "evil.example.com"},
	)
	_ = req
	// 使用单独实例（未设 PublicURL）验证返回回调地址不含 evil.example.com
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	_ = model.AutoMigrate(db)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cipher, _ := secret.NewAESGCMCipher("origin-test-key")
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	sessions := auth.NewRedisSessionStore(rdb)
	capSender := &testCodeCapture{}
	authenticator := auth.NewAuthenticator(users, admin, sessions, capSender, cipher, auth.NewGitHubClient("", ""), time.Hour)
	srvNoPublic := NewServer("127.0.0.1:0", &Deps{
		Users:        users,
		Admin:        admin,
		Auth:         authenticator,
		TrustedProxy: false,
		ServerAddr:   "127.0.0.1:8080",
	})
	_ = authenticator.SendEmailCode(context.Background(), "admin@example.com")
	reg, err := authenticator.Register(context.Background(), auth.RegisterInput{
		Username:  "admin1",
		Email:     "admin@example.com",
		Password:  "pass1234",
		EmailCode: capSender.code,
	})
	if err != nil {
		t.Fatalf("注册管理员失败: %v", err)
	}
	res := ut.PerformRequest(
		srvNoPublic.Engine,
		"GET",
		"/api/admin/github-auth",
		nil,
		ut.Header{Key: "Authorization", Value: "Bearer " + reg.Token},
		ut.Header{Key: "Host", Value: "127.0.0.1:8080"},
		ut.Header{Key: "X-Forwarded-Host", Value: "evil.example.com"},
	).Result()
	if res.StatusCode() != consts.StatusOK || bytes.Contains(res.Body(), []byte("evil.example.com")) {
		t.Fatalf("未启用 TrustedProxy 时不应采信 X-Forwarded-Host，got %s", res.Body())
	}
}

func TestPhase1BidirectionalAccountBindingHTTP(t *testing.T) {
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

	var currentGHID = int64(7001)
	var currentGHLogin = "email-gh-user"
	var currentGHEmail = ""
	ghServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "dev-bind-http",
				"user_code":        "ABCD-9999",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         1,
			})
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-http-bind"})
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    currentGHID,
				"login": currentGHLogin,
				"name":  "GH User",
				"email": currentGHEmail,
			})
		case "/user/emails":
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ghServer.Close)

	cipher, _ := secret.NewAESGCMCipher("http-bind-test-key")
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	sessions := auth.NewRedisSessionStore(rdb)
	capture := &testCodeCapture{}
	authenticator := auth.NewAuthenticator(users, admin, sessions, capture, cipher, auth.NewGitHubClient(ghServer.URL, ghServer.URL), time.Hour)
	srv := NewServer("127.0.0.1:0", &Deps{
		Users:     users,
		Admin:     admin,
		Auth:      authenticator,
		PublicURL: "http://127.0.0.1:8080",
	})

	// 1. 邮箱注册管理员并开启 GitHub Device Flow
	_, _ = doJSONRequest(t, srv, "POST", "/api/auth/email-code", "", map[string]string{"email": "emailuser@example.com"})
	status, regBody := doJSONRequest(t, srv, "POST", "/api/auth/register", "", map[string]string{
		"username":  "emailuser",
		"email":     "emailuser@example.com",
		"password":  "pass1234",
		"emailCode": capture.code,
	})
	if status != consts.StatusOK {
		t.Fatalf("注册失败: %d %s", status, regBody)
	}
	var emailLogin auth.LoginResult
	_ = json.Unmarshal(regBody, &emailLogin)
	if !emailLogin.User.EmailBound || !emailLogin.User.HasPassword || emailLogin.User.GitHub != nil {
		t.Fatalf("初始 UserView 字段异常: %+v", emailLogin.User)
	}

	status, _ = doJSONRequest(t, srv, "PUT", "/api/admin/github-auth", emailLogin.Token, map[string]any{
		"enabled":  true,
		"clientId": auth.DefaultGitHubClientID,
	})
	if status != consts.StatusOK {
		t.Fatalf("开启 GitHub 登录失败: %d", status)
	}

	// 2. 邮箱用户通过 Device Flow 绑定 GitHub -> 查询 /users/me -> 解绑
	status, startBody := doJSONRequest(t, srv, "POST", "/api/users/me/github/device/start", emailLogin.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(startBody, []byte(`"ABCD-9999"`)) {
		t.Fatalf("启动 GitHub 设备绑定失败: %d %s", status, startBody)
	}
	status, pollBody := doJSONRequest(t, srv, "POST", "/api/users/me/github/device/poll", emailLogin.Token, map[string]string{
		"deviceCode": "dev-bind-http",
	})
	if status != consts.StatusOK || !bytes.Contains(pollBody, []byte(`"email-gh-user"`)) {
		t.Fatalf("轮询 GitHub 设备绑定失败: %d %s", status, pollBody)
	}
	status, meBody := doJSONRequest(t, srv, "GET", "/api/users/me", emailLogin.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(meBody, []byte(`"email-gh-user"`)) || !bytes.Contains(meBody, []byte(`"emailBound":true`)) {
		t.Fatalf("/users/me 应包含 GitHub 绑定状态: %d %s", status, meBody)
	}

	status, unbindBody := doJSONRequest(t, srv, "DELETE", "/api/users/me/github", emailLogin.Token, nil)
	if status != consts.StatusOK || !bytes.Contains(unbindBody, []byte(`"github":null`)) {
		t.Fatalf("解绑 GitHub 失败: %d %s", status, unbindBody)
	}

	// 3. 开启 Web OAuth：邮箱用户绑定（含无 Bearer 拒绝校验）
	status, _ = doJSONRequest(t, srv, "PUT", "/api/admin/github-auth", emailLogin.Token, map[string]any{
		"enabled":      true,
		"clientId":     auth.DefaultGitHubClientID,
		"clientSecret": "sec-http-bind",
	})
	if status != consts.StatusOK {
		t.Fatalf("开启 GitHub Web OAuth 失败: %d", status)
	}
	status, authzBody := doJSONRequest(t, srv, "POST", "/api/users/me/github/oauth/authorize", emailLogin.Token, map[string]string{
		"redirect": "/settings",
	})
	if status != consts.StatusOK {
		t.Fatalf("发起 OAuth 绑定失败: %d %s", status, authzBody)
	}
	var bindAuthz auth.GitHubOAuthAuthorizeResult
	_ = json.Unmarshal(authzBody, &bindAuthz)

	// 无令牌调用绑定回调应返回 403
	status, _ = doJSONRequest(t, srv, "POST", "/api/auth/github/oauth/callback", "", map[string]string{
		"code":  "oauth-code",
		"state": bindAuthz.State,
	})
	if status != consts.StatusForbidden {
		t.Fatalf("未携带登录令牌兑换绑定回调应返回 403，got %d", status)
	}

	// 重新发起并携带同用户令牌完成绑定
	_, authzBody2 := doJSONRequest(t, srv, "POST", "/api/users/me/github/oauth/authorize", emailLogin.Token, map[string]string{
		"redirect": "/settings",
	})
	var bindAuthz2 auth.GitHubOAuthAuthorizeResult
	_ = json.Unmarshal(authzBody2, &bindAuthz2)
	status, cbBindBody := doJSONRequest(t, srv, "POST", "/api/auth/github/oauth/callback", emailLogin.Token, map[string]string{
		"code":  "oauth-code",
		"state": bindAuthz2.State,
	})
	if status != consts.StatusOK || !bytes.Contains(cbBindBody, []byte(`"action":"bind"`)) || !bytes.Contains(cbBindBody, []byte(`"email-gh-user"`)) {
		t.Fatalf("OAuth 绑定回调失败: %d %s", status, cbBindBody)
	}

	// 4. GitHub 新注册用户（无真实邮箱与密码）：解绑拦截 -> 绑定邮箱与密码 -> 邮箱登录 -> 成功解绑
	currentGHID = 7002
	currentGHLogin = "ghonly-http"
	_, loginAuthzBody := doJSONRequest(t, srv, "POST", "/api/auth/github/oauth/authorize", "", map[string]string{
		"redirect": "/dashboard",
	})
	var loginAuthz auth.GitHubOAuthAuthorizeResult
	_ = json.Unmarshal(loginAuthzBody, &loginAuthz)
	status, ghCbBody := doJSONRequest(t, srv, "POST", "/api/auth/github/oauth/callback", "", map[string]string{
		"code":  "oauth-code-login",
		"state": loginAuthz.State,
	})
	if status != consts.StatusOK {
		t.Fatalf("GitHub 用户登录建号失败: %d %s", status, ghCbBody)
	}
	var ghLoginCb auth.GitHubOAuthCallbackResult
	_ = json.Unmarshal(ghCbBody, &ghLoginCb)
	ghToken := ghLoginCb.Login.Token
	if ghLoginCb.Login.User.EmailBound || ghLoginCb.Login.User.HasPassword || ghLoginCb.Login.User.GitHub == nil {
		t.Fatalf("GitHub 新建用户初始绑定态异常: %+v", ghLoginCb.Login.User)
	}

	// 未绑定真实邮箱前拒绝解绑 GitHub
	status, _ = doJSONRequest(t, srv, "DELETE", "/api/users/me/github", ghToken, nil)
	if status != consts.StatusBadRequest {
		t.Fatalf("未绑定邮箱和密码前解绑 GitHub 应返回 400，got %d", status)
	}

	// 发送绑定邮箱验证码并完成邮箱+密码绑定
	status, _ = doJSONRequest(t, srv, "POST", "/api/users/me/email-code", ghToken, map[string]string{
		"email": "ghonly@example.com",
	})
	if status != consts.StatusNoContent {
		t.Fatalf("发送绑定邮箱验证码失败: %d", status)
	}
	status, bindEmailBody := doJSONRequest(t, srv, "POST", "/api/users/me/email", ghToken, map[string]string{
		"email":     "ghonly@example.com",
		"emailCode": capture.code,
		"password":  "ghpass123",
	})
	if status != consts.StatusOK || !bytes.Contains(bindEmailBody, []byte(`"emailBound":true`)) || !bytes.Contains(bindEmailBody, []byte(`"hasPassword":true`)) {
		t.Fatalf("绑定邮箱与密码失败: %d %s", status, bindEmailBody)
	}

	// 绑定后可使用邮箱+密码登录，也可安全解绑 GitHub
	status, _ = doJSONRequest(t, srv, "POST", "/api/auth/login", "", map[string]string{
		"account":  "ghonly@example.com",
		"password": "ghpass123",
	})
	if status != consts.StatusOK {
		t.Fatalf("绑定邮箱和密码后登录失败: %d", status)
	}
	status, _ = doJSONRequest(t, srv, "DELETE", "/api/users/me/github", ghToken, nil)
	if status != consts.StatusOK {
		t.Fatalf("绑定邮箱和密码后解绑 GitHub 失败: %d", status)
	}
}

func TestPhase1BidirectionalBindingEdgeHTTP(t *testing.T) {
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

	ghServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "dev-bind-admin",
				"user_code":        "ADMN-1111",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         1,
			})
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-edge-http"})
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    int64(8801),
				"login": "admin-gh-user",
				"name":  "Admin GH",
			})
		case "/user/emails":
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ghServer.Close)

	cipher, _ := secret.NewAESGCMCipher("http-edge-test-key")
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	sessions := auth.NewRedisSessionStore(rdb)
	capture := &testCodeCapture{}
	authenticator := auth.NewAuthenticator(users, admin, sessions, capture, cipher, auth.NewGitHubClient(ghServer.URL, ghServer.URL), time.Hour)
	srv := NewServer("127.0.0.1:0", &Deps{
		Users:     users,
		Admin:     admin,
		Auth:      authenticator,
		PublicURL: "http://127.0.0.1:8080",
	})

	// 注册管理员 Alice 与普通用户 Bob
	_, _ = doJSONRequest(t, srv, "POST", "/api/auth/email-code", "", map[string]string{"email": "alice@example.com"})
	status, regAliceBody := doJSONRequest(t, srv, "POST", "/api/auth/register", "", map[string]string{
		"username": "aliceadmin", "email": "alice@example.com", "password": "pass1234", "emailCode": capture.code,
	})
	if status != consts.StatusOK {
		t.Fatalf("注册 Alice 失败: %d %s", status, regAliceBody)
	}
	var aliceLogin auth.LoginResult
	_ = json.Unmarshal(regAliceBody, &aliceLogin)

	_, _ = doJSONRequest(t, srv, "POST", "/api/auth/email-code", "", map[string]string{"email": "bob@example.com"})
	status, regBobBody := doJSONRequest(t, srv, "POST", "/api/auth/register", "", map[string]string{
		"username": "bobuser", "email": "bob@example.com", "password": "pass1234", "emailCode": capture.code,
	})
	if status != consts.StatusOK {
		t.Fatalf("注册 Bob 失败: %d %s", status, regBobBody)
	}
	var bobLogin auth.LoginResult
	_ = json.Unmarshal(regBobBody, &bobLogin)

	// 启用 GitHub Device Flow 并绑定到 Alice
	_, _ = doJSONRequest(t, srv, "PUT", "/api/admin/github-auth", aliceLogin.Token, map[string]any{
		"enabled": true, "clientId": auth.DefaultGitHubClientID,
	})
	_, _ = doJSONRequest(t, srv, "POST", "/api/users/me/github/device/start", aliceLogin.Token, nil)
	status, _ = doJSONRequest(t, srv, "POST", "/api/users/me/github/device/poll", aliceLogin.Token, map[string]string{
		"deviceCode": "dev-bind-admin",
	})
	if status != consts.StatusOK {
		t.Fatalf("Alice 绑定 GitHub 失败: %d", status)
	}

	// PUT /api/users/me 应保留 emailBound、hasPassword 与 github 字段
	status, updateMeBody := doJSONRequest(t, srv, "PUT", "/api/users/me", aliceLogin.Token, map[string]any{
		"displayName":        "Alice Updated",
		"avatarUrl":          "https://example.com/a.png",
		"primaryLanguage":    "zh_cn",
		"secondaryLanguages": []string{"en_us"},
	})
	if status != consts.StatusOK {
		t.Fatalf("更新个人资料失败: %d %s", status, updateMeBody)
	}
	var updatedMe auth.UserView
	_ = json.Unmarshal(updateMeBody, &updatedMe)
	if !updatedMe.EmailBound || !updatedMe.HasPassword || updatedMe.GitHub == nil || updatedMe.GitHub.Login != "admin-gh-user" {
		t.Fatalf("PUT /api/users/me 丢失绑定字段: %+v", updatedMe)
	}

	// GET /api/admin/users 应准确返回各用户的 github 绑定态
	status, adminUsersBody := doJSONRequest(t, srv, "GET", "/api/admin/users", aliceLogin.Token, nil)
	if status != consts.StatusOK {
		t.Fatalf("获取管理员用户列表失败: %d %s", status, adminUsersBody)
	}
	var adminUsers []auth.UserView
	_ = json.Unmarshal(adminUsersBody, &adminUsers)
	if len(adminUsers) != 2 {
		t.Fatalf("期望 2 名用户，got %d", len(adminUsers))
	}
	var foundAliceGH, foundBobNil bool
	for _, u := range adminUsers {
		if u.Username == "aliceadmin" && u.GitHub != nil && u.GitHub.Login == "admin-gh-user" {
			foundAliceGH = true
		}
		if u.Username == "bobuser" && u.GitHub == nil {
			foundBobNil = true
		}
	}
	if !foundAliceGH || !foundBobNil {
		t.Fatalf("GET /api/admin/users github 字段异常: %+v", adminUsers)
	}

	// 已有密码的用户调用 POST /api/users/me/email 传 password 必须返回 400
	_, _ = doJSONRequest(t, srv, "POST", "/api/users/me/email-code", bobLogin.Token, map[string]string{"email": "bob2@example.com"})
	status, _ = doJSONRequest(t, srv, "POST", "/api/users/me/email", bobLogin.Token, map[string]string{
		"email": "bob2@example.com", "emailCode": capture.code, "password": "newpassword1",
	})
	if status != consts.StatusBadRequest {
		t.Fatalf("已有密码用户绑定邮箱传 password 应返回 400，got %d", status)
	}

	// 开启 Web OAuth：用 Alice 的令牌兑换 Bob 发起的绑定 state 必须返回 403
	_, _ = doJSONRequest(t, srv, "PUT", "/api/admin/github-auth", aliceLogin.Token, map[string]any{
		"enabled": true, "clientId": auth.DefaultGitHubClientID, "clientSecret": "edge-sec",
	})
	_, bobAuthzBody := doJSONRequest(t, srv, "POST", "/api/users/me/github/oauth/authorize", bobLogin.Token, map[string]string{
		"redirect": "/settings",
	})
	var bobAuthz auth.GitHubOAuthAuthorizeResult
	_ = json.Unmarshal(bobAuthzBody, &bobAuthz)
	status, _ = doJSONRequest(t, srv, "POST", "/api/auth/github/oauth/callback", aliceLogin.Token, map[string]string{
		"code": "oauth-cross", "state": bobAuthz.State,
	})
	if status != consts.StatusForbidden {
		t.Fatalf("跨用户兑换 OAuth 绑定回调应返回 403，got %d", status)
	}
}

type capturedSMTPHTTPMail struct {
	cfg      config.SMTP
	to       string
	subject  string
	textBody string
}

type testSMTPHTTPDeliverer struct {
	mu    sync.Mutex
	mails []capturedSMTPHTTPMail
}

func (d *testSMTPHTTPDeliverer) Deliver(_ context.Context, cfg config.SMTP, to, subject, textBody string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.mails = append(d.mails, capturedSMTPHTTPMail{
		cfg:      cfg,
		to:       to,
		subject:  subject,
		textBody: textBody,
	})
	return nil
}

func (d *testSMTPHTTPDeliverer) list() []capturedSMTPHTTPMail {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]capturedSMTPHTTPMail, len(d.mails))
	copy(out, d.mails)
	return out
}

func TestPhase1AdminSMTPConfigHTTP(t *testing.T) {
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

	cipher, err := secret.NewAESGCMCipher("http-smtp-test-key")
	if err != nil {
		t.Fatalf("构造测试加密器失败: %v", err)
	}
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	sessions := auth.NewRedisSessionStore(rdb)
	deliverer := &testSMTPHTTPDeliverer{}
	fallback := config.SMTP{
		Host:     "smtp.file.example.com",
		Port:     465,
		Username: "file@example.com",
		Password: "file-password",
		From:     "TransCraft <file@example.com>",
		UseTLS:   true,
	}
	mailer := auth.NewMailer(fallback, admin, cipher, deliverer)
	authenticator := auth.NewAuthenticator(users, admin, sessions, mailer, cipher, auth.NewGitHubClient("", ""), time.Hour)
	srv := NewServer("127.0.0.1:0", &Deps{
		Users:     users,
		Admin:     admin,
		Auth:      authenticator,
		Mailer:    mailer,
		PublicURL: "http://127.0.0.1:8080",
	})

	ctx := context.Background()
	hash, err := auth.HashPassword("pass1234")
	if err != nil {
		t.Fatalf("生成测试密码哈希失败: %v", err)
	}
	for _, u := range []*model.User{
		{Username: "smtpowner", Email: "owner@example.com", PasswordHash: hash, DisplayName: "Owner", Role: "owner"},
		{Username: "smtpadmin", Email: "admin@example.com", PasswordHash: hash, DisplayName: "Admin", Role: "admin"},
		{Username: "normaluser", Email: "normal@example.com", PasswordHash: hash, DisplayName: "Normal", Role: "user"},
	} {
		if err := users.Create(ctx, u); err != nil {
			t.Fatalf("创建测试用户 %s 失败: %v", u.Username, err)
		}
	}

	loginAs := func(account string) auth.LoginResult {
		t.Helper()
		status, body := doJSONRequest(t, srv, "POST", "/api/auth/login", "", map[string]string{
			"account": account, "password": "pass1234",
		})
		if status != consts.StatusOK {
			t.Fatalf("登录 %s 失败: %d %s", account, status, body)
		}
		var out auth.LoginResult
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("解析登录响应失败: %v", err)
		}
		return out
	}

	ownerLogin := loginAs("smtpowner")
	adminLogin := loginAs("smtpadmin")
	normalLogin := loginAs("normaluser")

	// 1. 普通用户访问管理 SMTP 接口应返回 403
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{"GET", "/api/admin/smtp", nil},
		{"PUT", "/api/admin/smtp", map[string]any{"enabled": true, "host": "smtp.x.com", "port": 587, "from": "a@b.com"}},
		{"POST", "/api/admin/smtp/test", map[string]string{"to": "a@b.com"}},
	} {
		status, _ := doJSONRequest(t, srv, tc.method, tc.path, normalLogin.Token, tc.body)
		if status != consts.StatusForbidden {
			t.Fatalf("普通用户请求 %s %s 应返回 403，got %d", tc.method, tc.path, status)
		}
	}

	// 2. 初始 GET /api/admin/smtp（使用 admin 角色）回退展示配置文件来源且绝不返回明文密码
	status, getBody := doJSONRequest(t, srv, "GET", "/api/admin/smtp", adminLogin.Token, nil)
	if status != consts.StatusOK {
		t.Fatalf("admin 获取 SMTP 配置失败: %d %s", status, getBody)
	}
	if bytes.Contains(getBody, []byte("file-password")) || !bytes.Contains(getBody, []byte(`"source":"file"`)) {
		t.Fatalf("GET /api/admin/smtp 响应异常或泄露明文密码: %s", getBody)
	}

	// 3. 非法配置或跨端口降级不带新密码应返回 400
	status, _ = doJSONRequest(t, srv, "PUT", "/api/admin/smtp", ownerLogin.Token, map[string]any{
		"enabled": true, "host": "smtp.example.com:587", "port": 587, "from": "a@b.com",
	})
	if status != consts.StatusBadRequest {
		t.Fatalf("host 含端口应返回 400，got %d", status)
	}
	status, _ = doJSONRequest(t, srv, "PUT", "/api/admin/smtp", ownerLogin.Token, map[string]any{
		"enabled": true, "host": "smtp.file.example.com", "port": 587, "username": "file@example.com", "from": "file@example.com", "useTls": true,
	})
	if status != consts.StatusBadRequest {
		t.Fatalf("修改端口未重填密码时应返回 400，got %d", status)
	}

	// 4. PUT /api/admin/smtp 更新为数据库配置并加密保存新密码
	status, putBody := doJSONRequest(t, srv, "PUT", "/api/admin/smtp", adminLogin.Token, map[string]any{
		"enabled":  true,
		"host":     "smtp.live.example.com",
		"port":     587,
		"username": "noreply@live.example.com",
		"password": "db-secret-password",
		"from":     "TransCraft Live <noreply@live.example.com>",
		"useTls":   true,
	})
	if status != consts.StatusOK {
		t.Fatalf("保存 SMTP 配置失败: %d %s", status, putBody)
	}
	if bytes.Contains(putBody, []byte("db-secret-password")) || !bytes.Contains(putBody, []byte(`"source":"database"`)) || !bytes.Contains(putBody, []byte(`"hasPassword":true`)) {
		t.Fatalf("PUT /api/admin/smtp 响应异常或泄露明文密码: %s", putBody)
	}

	// 5. POST /api/admin/smtp/test 降级 TLS 不重填密码应返回 400，正常测试返回 204 并实际带库内密码发信
	status, _ = doJSONRequest(t, srv, "POST", "/api/admin/smtp/test", ownerLogin.Token, map[string]any{
		"to": "check@example.com", "useTls": false,
	})
	if status != consts.StatusBadRequest {
		t.Fatalf("测试发信降级 TLS 且未重填密码应返回 400，got %d", status)
	}
	status, testBody := doJSONRequest(t, srv, "POST", "/api/admin/smtp/test", ownerLogin.Token, map[string]any{
		"to": "check@example.com",
	})
	if status != consts.StatusNoContent {
		t.Fatalf("发送 SMTP 测试邮件失败: %d %s", status, testBody)
	}
	mails := deliverer.list()
	if len(mails) != 1 || mails[0].cfg.Host != "smtp.live.example.com" || mails[0].cfg.Password != "db-secret-password" || mails[0].to != "check@example.com" {
		t.Fatalf("测试邮件投递参数异常: %+v", mails)
	}

	// 6. 注册验证码接口 /api/auth/email-code 立即采用保存后的数据库 SMTP 配置发信
	status, codeBody := doJSONRequest(t, srv, "POST", "/api/auth/email-code", "", map[string]string{
		"email": "newuser@example.com",
	})
	if status != consts.StatusNoContent {
		t.Fatalf("发送注册验证码失败: %d %s", status, codeBody)
	}
	mails = deliverer.list()
	if len(mails) != 2 || mails[1].cfg.Host != "smtp.live.example.com" || mails[1].to != "newuser@example.com" {
		t.Fatalf("注册验证码未切换至新保存的 SMTP 配置: %+v", mails)
	}

	// 7. clearPassword 清空已保存密码后返回 hasPassword=false
	status, clearedBody := doJSONRequest(t, srv, "PUT", "/api/admin/smtp", ownerLogin.Token, map[string]any{
		"enabled":       true,
		"host":          "smtp.live.example.com",
		"port":          587,
		"username":      "",
		"clearPassword": true,
		"from":          "noreply@live.example.com",
		"useTls":        true,
	})
	if status != consts.StatusOK || !bytes.Contains(clearedBody, []byte(`"hasPassword":false`)) {
		t.Fatalf("clearPassword 清空密码失败: %d %s", status, clearedBody)
	}
}

func TestGitHubAvatarEndpoints(t *testing.T) {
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

	ghServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "dev-avatar-http",
				"user_code":        "AVHT-1234",
				"verification_uri": "https://github.com/login/device",
				"expires_in":       900,
				"interval":         1,
			})
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_http_avatar"})
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         5566,
				"login":      "http-octo",
				"name":       "HTTP Octo",
				"avatar_url": "https://avatars.example.com/u/5566",
			})
		case "/user/emails":
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ghServer.Close)

	cipher, _ := secret.NewAESGCMCipher("http-avatar-test-key")
	users := store.NewUserStore(db)
	admin := store.NewAdminStore(db)
	sessions := auth.NewRedisSessionStore(rdb)
	capture := &testCodeCapture{}
	authenticator := auth.NewAuthenticator(users, admin, sessions, capture, cipher, auth.NewGitHubClient(ghServer.URL, ghServer.URL), time.Hour)
	srv := NewServer("127.0.0.1:0", &Deps{
		Users:     users,
		Admin:     admin,
		Auth:      authenticator,
		PublicURL: "http://127.0.0.1:8080",
	})

	_, _ = doJSONRequest(t, srv, "POST", "/api/auth/email-code", "", map[string]string{"email": "avataruser@example.com"})
	status, regBody := doJSONRequest(t, srv, "POST", "/api/auth/register", "", map[string]string{
		"username": "avataruser", "email": "avataruser@example.com", "password": "pass1234", "emailCode": capture.code,
	})
	if status != consts.StatusOK {
		t.Fatalf("注册测试用户失败: %d %s", status, regBody)
	}
	var login auth.LoginResult
	_ = json.Unmarshal(regBody, &login)

	_, _ = doJSONRequest(t, srv, "PUT", "/api/admin/github-auth", login.Token, map[string]any{
		"enabled": true, "clientId": auth.DefaultGitHubClientID,
	})
	_, _ = doJSONRequest(t, srv, "POST", "/api/users/me/github/device/start", login.Token, nil)
	status, bindBody := doJSONRequest(t, srv, "POST", "/api/users/me/github/device/poll", login.Token, map[string]string{
		"deviceCode": "dev-avatar-http",
	})
	if status != consts.StatusOK {
		t.Fatalf("绑定 GitHub 失败: %d %s", status, bindBody)
	}

	// GET /api/users/me、GET /api/users 与 GET /api/users/:username 均应直接返回 GitHub 头像
	status, meBody := doJSONRequest(t, srv, "GET", "/api/users/me", login.Token, nil)
	if status != consts.StatusOK {
		t.Fatalf("GET /api/users/me 失败: %d %s", status, meBody)
	}
	var meView auth.UserView
	_ = json.Unmarshal(meBody, &meView)
	if meView.AvatarURL != "https://avatars.example.com/u/5566" || meView.GitHub == nil || meView.GitHub.AvatarURL != "https://avatars.example.com/u/5566" {
		t.Fatalf("GET /api/users/me 应回退 GitHub 头像: %+v", meView)
	}

	status, searchBody := doJSONRequest(t, srv, "GET", "/api/users?q=avataruser", login.Token, nil)
	if status != consts.StatusOK {
		t.Fatalf("GET /api/users 失败: %d %s", status, searchBody)
	}
	var searchList []struct {
		Username  string `json:"username"`
		AvatarURL string `json:"avatarUrl"`
	}
	_ = json.Unmarshal(searchBody, &searchList)
	if len(searchList) != 1 || searchList[0].AvatarURL != "https://avatars.example.com/u/5566" {
		t.Fatalf("GET /api/users 未返回 GitHub 头像: %+v", searchList)
	}

	status, pubBody := doJSONRequest(t, srv, "GET", "/api/users/avataruser", login.Token, nil)
	if status != consts.StatusOK {
		t.Fatalf("GET /api/users/avataruser 失败: %d %s", status, pubBody)
	}
	var pubView struct {
		AvatarURL string `json:"avatarUrl"`
	}
	_ = json.Unmarshal(pubBody, &pubView)
	if pubView.AvatarURL != "https://avatars.example.com/u/5566" {
		t.Fatalf("公开主页未返回 GitHub 头像: %+v", pubView)
	}

	// 自定义头像可覆盖 GitHub 头像，清空后自动恢复 GitHub 头像
	status, customResp := doJSONRequest(t, srv, "PUT", "/api/users/me", login.Token, map[string]any{
		"displayName":        "Avatar User",
		"avatarUrl":          "https://cdn.example.com/override.png",
		"primaryLanguage":    "zh_cn",
		"secondaryLanguages": []string{},
	})
	if status != consts.StatusOK {
		t.Fatalf("设置自定义头像失败: %d %s", status, customResp)
	}
	var customView auth.UserView
	_ = json.Unmarshal(customResp, &customView)
	if customView.AvatarURL != "https://cdn.example.com/override.png" {
		t.Fatalf("自定义头像覆盖未生效: %+v", customView)
	}

	status, clearedResp := doJSONRequest(t, srv, "PUT", "/api/users/me", login.Token, map[string]any{
		"displayName":        "Avatar User",
		"avatarUrl":          "",
		"primaryLanguage":    "zh_cn",
		"secondaryLanguages": []string{},
	})
	if status != consts.StatusOK {
		t.Fatalf("清空自定义头像失败: %d %s", status, clearedResp)
	}
	var restoredView auth.UserView
	_ = json.Unmarshal(clearedResp, &restoredView)
	if restoredView.AvatarURL != "https://avatars.example.com/u/5566" {
		t.Fatalf("清空自定义头像后应恢复 GitHub 头像: %+v", restoredView)
	}
}

