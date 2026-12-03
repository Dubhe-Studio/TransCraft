package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
