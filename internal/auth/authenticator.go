package auth

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"transcraft/internal/model"
	"transcraft/internal/secret"
	"transcraft/internal/store"
)

const (
	// DefaultGitHubClientID 为平台内置的默认 GitHub 应用 Client ID，支持无密钥设备流登录。
	DefaultGitHubClientID = "Ov23liVqWMFuycFQKwaJ"

	// SettingRegisterInvite 存储是否开启注册必须校验邀请码的布尔 JSON。
	SettingRegisterInvite = "register.invite_required"
	// SettingGitHubAuth 存储 GitHub 登录配置与加密密钥的 JSON。
	SettingGitHubAuth = "auth.github"

	emailCodeTTL  = 10 * time.Minute
	oauthStateTTL = 10 * time.Minute
)

// InputError 表示因参数非法、认证失败或状态失效导致的预期业务错误，携带目标 HTTP 状态码。
type InputError struct {
	Status  int
	Message string
}

func (e *InputError) Error() string {
	return e.Message
}

// UserView 为返回给前端的当前登录用户摘要结构，字段名与前端 TypeScript 契约一致。
type UserView struct {
	ID                 uint64   `json:"id"`
	Username           string   `json:"username"`
	DisplayName        string   `json:"displayName"`
	AvatarURL          string   `json:"avatarUrl"`
	Role               string   `json:"role"`
	PrimaryLanguage    string   `json:"primaryLanguage"`
	SecondaryLanguages []string `json:"secondaryLanguages"`
}

// LoginResult 为登录、注册与 GitHub 登录成功后统一返回的会话凭证和用户信息。
type LoginResult struct {
	Token string   `json:"token"`
	User  UserView `json:"user"`
}

// RegisterInput 封装账号注册接口所需的全部字段。
type RegisterInput struct {
	Username   string `json:"username"`
	Email      string `json:"email"`
	Password   string `json:"password"`
	EmailCode  string `json:"emailCode"`
	InviteCode string `json:"inviteCode"`
}

// GitHubPublicConfig 公开暴露给登录与注册页面的 GitHub 登录可用状态和认证模式。
type GitHubPublicConfig struct {
	Enabled  bool   `json:"enabled"`
	Mode     string `json:"mode"`
	ClientID string `json:"clientId"`
}

// GitHubAdminConfig 暴露给管理后台的 GitHub 登录配置，不包含明文 Client Secret。
type GitHubAdminConfig struct {
	Enabled         bool   `json:"enabled"`
	ClientID        string `json:"clientId"`
	HasClientSecret bool   `json:"hasClientSecret"`
	Mode            string `json:"mode"`
	DefaultClientID string `json:"defaultClientId"`
	CallbackURL     string `json:"callbackUrl"`
}

// GitHubConfigUpdate 描述管理员提交更新 GitHub 登录配置时的参数。
type GitHubConfigUpdate struct {
	Enabled           bool    `json:"enabled"`
	ClientID          string  `json:"clientId"`
	ClientSecret      *string `json:"clientSecret"`
	ClearClientSecret bool    `json:"clearClientSecret"`
}

// GitHubDeviceStart 返回给前端弹窗展示的设备流核验码与轮询参数。
type GitHubDeviceStart struct {
	DeviceCode      string `json:"deviceCode"`
	UserCode        string `json:"userCode"`
	VerificationURI string `json:"verificationUri"`
	ExpiresIn       int    `json:"expiresIn"`
	Interval        int    `json:"interval"`
}

// GitHubDevicePollResult 返回单次设备授权轮询结果，授权成功时附带站内登录会话。
type GitHubDevicePollResult struct {
	Status   string       `json:"status"`
	Interval int          `json:"interval,omitempty"`
	Login    *LoginResult `json:"login,omitempty"`
}

// GitHubOAuthAuthorizeResult 返回网页开放授权跳转地址与防伪 state。
type GitHubOAuthAuthorizeResult struct {
	AuthorizeURL string `json:"authorizeUrl"`
	State        string `json:"state"`
}

// GitHubOAuthCallbackResult 返回网页开放授权兑换后的站内登录会话与安全回跳路径。
type GitHubOAuthCallbackResult struct {
	Login        LoginResult `json:"login"`
	RedirectPath string      `json:"redirectPath"`
}

type storedGitHubConfig struct {
	Enabled               bool   `json:"enabled"`
	ClientID              string `json:"clientId"`
	EncryptedClientSecret string `json:"encryptedClientSecret"`
}

// Authenticator 聚合本地账号注册登录、会话校验以及 GitHub 双模式登录的业务逻辑。
type Authenticator struct {
	users      store.UserStore
	admin      store.AdminStore
	sessions   SessionStore
	sender     CodeSender
	cipher     secret.Cipher
	github     GitHubClient
	sessionTTL time.Duration
}

// NewAuthenticator 构造认证协调核心对象。
func NewAuthenticator(
	users store.UserStore,
	admin store.AdminStore,
	sessions SessionStore,
	sender CodeSender,
	cipher secret.Cipher,
	github GitHubClient,
	sessionTTL time.Duration,
) *Authenticator {
	if sessionTTL <= 0 {
		sessionTTL = 7 * 24 * time.Hour
	}
	return &Authenticator{
		users:      users,
		admin:      admin,
		sessions:   sessions,
		sender:     sender,
		cipher:     cipher,
		github:     github,
		sessionTTL: sessionTTL,
	}
}

// ToUserView 将数据库用户实体转换为响应视图并兜底非空切片字段。
func ToUserView(user *model.User) UserView {
	secondary := []string(user.SecondaryLanguages)
	if secondary == nil {
		secondary = []string{}
	}
	return UserView{
		ID:                 user.ID,
		Username:           user.Username,
		DisplayName:        user.DisplayName,
		AvatarURL:          user.AvatarURL,
		Role:               user.Role,
		PrimaryLanguage:    user.PrimaryLanguage,
		SecondaryLanguages: secondary,
	}
}

// SafeRedirectPath 过滤登录成功后的回跳路径，仅放行站内相对路径并防御 //、/\ 与控制字符绕过。
func SafeRedirectPath(target string) string {
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || strings.HasPrefix(target, "/\\") {
		return "/dashboard"
	}
	for _, r := range target {
		if r < 0x20 || r == 0x7f {
			return "/dashboard"
		}
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.IsAbs() || parsed.Host != "" {
		return "/dashboard"
	}
	return target
}

func validateEmailAddress(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 255 || !strings.Contains(trimmed, "@") {
		return "", &InputError{Status: 400, Message: "邮箱格式不正确或长度超过 255 个字符"}
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr.Address != trimmed {
		return "", &InputError{Status: 400, Message: "邮箱格式不正确"}
	}
	return strings.ToLower(trimmed), nil
}

func generateSixDigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", fmt.Errorf("生成邮箱验证码失败: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// SendEmailCode 生成 6 位验证码并缓存至 Redis，随后通过配置渠道发信或开发日志输出。
func (a *Authenticator) SendEmailCode(ctx context.Context, rawEmail string) error {
	email, err := validateEmailAddress(rawEmail)
	if err != nil {
		return err
	}
	code, err := generateSixDigitCode()
	if err != nil {
		return err
	}
	if err := a.sessions.SaveEmailCode(ctx, email, code, emailCodeTTL); err != nil {
		return fmt.Errorf("保存验证码失败: %w", err)
	}
	if err := a.sender.SendEmailCode(ctx, email, code); err != nil {
		return fmt.Errorf("发送验证码邮件失败: %w", err)
	}
	return nil
}

// RegisterInviteRequired 查询当前是否开启了邀请码注册限制。
func (a *Authenticator) RegisterInviteRequired(ctx context.Context) (bool, error) {
	raw, found, err := a.admin.GetSetting(ctx, SettingRegisterInvite)
	if err != nil || !found {
		return false, err
	}
	var cfg struct {
		InviteRequired bool `json:"inviteRequired"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return false, fmt.Errorf("解析注册配置失败: %w", err)
	}
	return cfg.InviteRequired, nil
}

// SetRegisterInviteRequired 更新站点注册是否必须填写邀请码的配置。
func (a *Authenticator) SetRegisterInviteRequired(ctx context.Context, required bool) error {
	payload, err := json.Marshal(struct {
		InviteRequired bool `json:"inviteRequired"`
	}{InviteRequired: required})
	if err != nil {
		return err
	}
	return a.admin.SetSetting(ctx, SettingRegisterInvite, string(payload))
}

// Register 完成邮箱验证码校验、邀请码原子核销、账号持久化并签发初始会话。
func (a *Authenticator) Register(ctx context.Context, input RegisterInput) (*LoginResult, error) {
	username := strings.TrimSpace(input.Username)
	if username == "" || len(username) > 64 || strings.ContainsAny(username, " \t\r\n/") {
		return nil, &InputError{Status: 400, Message: "用户名不能为空、超过 64 字符或包含空格与斜杠"}
	}
	email, err := validateEmailAddress(input.Email)
	if err != nil {
		return nil, err
	}
	if len(input.Password) < 6 {
		return nil, &InputError{Status: 400, Message: "密码长度至少为 6 位"}
	}
	if strings.TrimSpace(input.EmailCode) == "" {
		return nil, &InputError{Status: 400, Message: "请填写邮箱验证码"}
	}

	ok, err := a.sessions.VerifyAndConsumeEmailCode(ctx, email, input.EmailCode)
	if err != nil {
		return nil, fmt.Errorf("校验邮箱验证码失败: %w", err)
	}
	if !ok {
		return nil, &InputError{Status: 400, Message: "邮箱验证码无效或已过期"}
	}

	requireInvite, err := a.RegisterInviteRequired(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取注册配置失败: %w", err)
	}

	hash, err := HashPassword(input.Password)
	if err != nil {
		return nil, err
	}
	user := &model.User{
		Username:           username,
		Email:              email,
		PasswordHash:       hash,
		DisplayName:        username,
		PrimaryLanguage:    "zh_cn",
		SecondaryLanguages: model.StringSlice{},
	}
	if err := a.users.CreateWithInvite(ctx, user, input.InviteCode, requireInvite); err != nil {
		if errors.Is(err, store.ErrInvalidInvite) {
			return nil, &InputError{Status: 400, Message: "邀请码无效或已被使用"}
		}
		if errors.Is(err, store.ErrConflict) {
			return nil, &InputError{Status: 409, Message: "用户名或邮箱已被注册"}
		}
		return nil, err
	}

	token, err := a.sessions.CreateSession(ctx, user.ID, a.sessionTTL)
	if err != nil {
		return nil, err
	}
	return &LoginResult{
		Token: token,
		User:  ToUserView(user),
	}, nil
}

// Login 验证账号与口令并返回新签发的会话。
func (a *Authenticator) Login(ctx context.Context, account, password string) (*LoginResult, error) {
	trimmed := strings.TrimSpace(account)
	if trimmed == "" || password == "" {
		return nil, &InputError{Status: 400, Message: "账号与密码不能为空"}
	}
	user, err := a.users.FindByAccount(ctx, trimmed)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, &InputError{Status: 401, Message: "账号或密码错误"}
		}
		return nil, err
	}
	if user.PasswordHash == "" {
		return nil, &InputError{Status: 400, Message: "该账号尚未设置本地密码，请使用 GitHub 登录"}
	}
	if !VerifyPassword(password, user.PasswordHash) {
		return nil, &InputError{Status: 401, Message: "账号或密码错误"}
	}
	token, err := a.sessions.CreateSession(ctx, user.ID, a.sessionTTL)
	if err != nil {
		return nil, err
	}
	return &LoginResult{
		Token: token,
		User:  ToUserView(user),
	}, nil
}

// ResolveSession 根据 Bearer 令牌读取当前有效用户信息。
func (a *Authenticator) ResolveSession(ctx context.Context, token string) (*model.User, error) {
	uid, err := a.sessions.GetSessionUserID(ctx, token)
	if err != nil {
		return nil, err
	}
	user, err := a.users.FindByID(ctx, uid)
	if err != nil {
		return nil, err
	}
	return user, nil
}

// Logout 使当前请求携带的会话令牌失效。
func (a *Authenticator) Logout(ctx context.Context, token string) error {
	return a.sessions.DeleteSession(ctx, token)
}

// ChangePassword 校验旧密码后更新口令哈希，并注销该用户的其他旧会话令牌。
func (a *Authenticator) ChangePassword(ctx context.Context, userID uint64, currentToken, oldPassword, newPassword string) error {
	if len(newPassword) < 6 {
		return &InputError{Status: 400, Message: "新密码长度至少为 6 位"}
	}
	user, err := a.users.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &InputError{Status: 404, Message: "用户不存在"}
		}
		return err
	}
	if user.PasswordHash != "" && !VerifyPassword(oldPassword, user.PasswordHash) {
		return &InputError{Status: 400, Message: "原密码不正确"}
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := a.users.UpdatePasswordHash(ctx, userID, hash); err != nil {
		return err
	}
	// 保留当前会话，仅吊销同一账号在其他终端的历史会话
	return a.sessions.DeleteUserSessions(ctx, userID, currentToken)
}

func (a *Authenticator) loadStoredGitHubConfig(ctx context.Context) (storedGitHubConfig, error) {
	cfg := storedGitHubConfig{
		Enabled:  false,
		ClientID: DefaultGitHubClientID,
	}
	raw, found, err := a.admin.GetSetting(ctx, SettingGitHubAuth)
	if err != nil || !found {
		return cfg, err
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return cfg, fmt.Errorf("解析 GitHub 登录配置失败: %w", err)
	}
	if strings.TrimSpace(cfg.ClientID) == "" {
		cfg.ClientID = DefaultGitHubClientID
	}
	return cfg, nil
}

func gitHubMode(cfg storedGitHubConfig) string {
	if strings.TrimSpace(cfg.EncryptedClientSecret) != "" {
		return "oauth"
	}
	return "device_flow"
}

// GetGitHubPublicConfig 返回公开的 GitHub 登录开关及当前认证模式。
func (a *Authenticator) GetGitHubPublicConfig(ctx context.Context) (*GitHubPublicConfig, error) {
	cfg, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}
	return &GitHubPublicConfig{
		Enabled:  cfg.Enabled,
		Mode:     gitHubMode(cfg),
		ClientID: cfg.ClientID,
	}, nil
}

// GetGitHubAdminConfig 返回管理端可见的脱敏配置与回调地址。
func (a *Authenticator) GetGitHubAdminConfig(ctx context.Context, origin string) (*GitHubAdminConfig, error) {
	cfg, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(origin, "/")
	return &GitHubAdminConfig{
		Enabled:         cfg.Enabled,
		ClientID:        cfg.ClientID,
		HasClientSecret: strings.TrimSpace(cfg.EncryptedClientSecret) != "",
		Mode:            gitHubMode(cfg),
		DefaultClientID: DefaultGitHubClientID,
		CallbackURL:     base + "/auth/github/callback",
	}, nil
}

// UpdateGitHubAdminConfig 更新 GitHub 登录开关、Client ID 与加密保存的可选 Client Secret。
func (a *Authenticator) UpdateGitHubAdminConfig(ctx context.Context, input GitHubConfigUpdate, origin string) (*GitHubAdminConfig, error) {
	clientID := strings.TrimSpace(input.ClientID)
	if input.Enabled && clientID == "" {
		return nil, &InputError{Status: 400, Message: "启用 GitHub 登录时必须填写 Client ID"}
	}
	if clientID == "" {
		clientID = DefaultGitHubClientID
	}

	current, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}

	encryptedSecret := current.EncryptedClientSecret
	if input.ClearClientSecret {
		encryptedSecret = ""
	} else if input.ClientSecret != nil && strings.TrimSpace(*input.ClientSecret) != "" {
		encrypted, err := a.cipher.Encrypt(strings.TrimSpace(*input.ClientSecret))
		if err != nil {
			return nil, fmt.Errorf("加密 GitHub Client Secret 失败: %w", err)
		}
		encryptedSecret = encrypted
	}

	next := storedGitHubConfig{
		Enabled:               input.Enabled,
		ClientID:              clientID,
		EncryptedClientSecret: encryptedSecret,
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	if err := a.admin.SetSetting(ctx, SettingGitHubAuth, string(raw)); err != nil {
		return nil, err
	}
	return a.GetGitHubAdminConfig(ctx, origin)
}

// StartGitHubDeviceFlow 申请 GitHub 设备流核验码；仅在未配置 Client Secret 时可用。
func (a *Authenticator) StartGitHubDeviceFlow(ctx context.Context) (*GitHubDeviceStart, error) {
	cfg, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, &InputError{Status: 400, Message: "站点尚未启用 GitHub 登录"}
	}
	if gitHubMode(cfg) != "device_flow" {
		return nil, &InputError{Status: 400, Message: "当前已配置 Client Secret，请使用 Web OAuth 登录流程"}
	}
	resp, err := a.github.RequestDeviceCode(ctx, cfg.ClientID)
	if err != nil {
		return nil, err
	}
	return &GitHubDeviceStart{
		DeviceCode:      resp.DeviceCode,
		UserCode:        resp.UserCode,
		VerificationURI: resp.VerificationURI,
		ExpiresIn:       resp.ExpiresIn,
		Interval:        resp.Interval,
	}, nil
}

// PollGitHubDeviceFlow 轮询 GitHub 设备授权结果并在确认后完成站内账号绑定与登录。
func (a *Authenticator) PollGitHubDeviceFlow(ctx context.Context, deviceCode string) (*GitHubDevicePollResult, error) {
	code := strings.TrimSpace(deviceCode)
	if code == "" {
		return nil, &InputError{Status: 400, Message: "缺少设备授权码"}
	}
	cfg, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || gitHubMode(cfg) != "device_flow" {
		return nil, &InputError{Status: 400, Message: "当前未启用 GitHub 设备授权登录"}
	}

	tok, err := a.github.PollDeviceToken(ctx, cfg.ClientID, code)
	if err != nil {
		return nil, err
	}
	switch tok.Error {
	case "":
		if tok.AccessToken == "" {
			return nil, &InputError{Status: 400, Message: "GitHub 未返回有效访问令牌"}
		}
		ghUser, err := a.github.FetchUser(ctx, tok.AccessToken)
		if err != nil {
			return nil, err
		}
		login, err := a.loginWithGitHubUser(ctx, ghUser)
		if err != nil {
			return nil, err
		}
		return &GitHubDevicePollResult{
			Status: "authorized",
			Login:  login,
		}, nil
	case "authorization_pending":
		return &GitHubDevicePollResult{Status: "pending", Interval: tok.Interval}, nil
	case "slow_down":
		return &GitHubDevicePollResult{Status: "slow_down", Interval: tok.Interval}, nil
	case "expired_token":
		return &GitHubDevicePollResult{Status: "expired"}, nil
	case "access_denied":
		return &GitHubDevicePollResult{Status: "denied"}, nil
	default:
		msg := tok.ErrorDescription
		if msg == "" {
			msg = tok.Error
		}
		return nil, &InputError{Status: 400, Message: "GitHub 授权失败: " + msg}
	}
}

// StartGitHubOAuthAuthorize 签发一次性 state 并构造跳转 GitHub 网页授权的地址。
func (a *Authenticator) StartGitHubOAuthAuthorize(ctx context.Context, origin, rawRedirect string) (*GitHubOAuthAuthorizeResult, error) {
	cfg, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || gitHubMode(cfg) != "oauth" {
		return nil, &InputError{Status: 400, Message: "当前未配置 Client Secret，无法使用 Web OAuth 登录"}
	}
	state, err := randomHexToken(16)
	if err != nil {
		return nil, err
	}
	redirectPath := SafeRedirectPath(rawRedirect)
	if err := a.sessions.SaveOAuthState(ctx, state, redirectPath, oauthStateTTL); err != nil {
		return nil, err
	}

	params := url.Values{}
	params.Set("client_id", cfg.ClientID)
	params.Set("redirect_uri", strings.TrimRight(origin, "/")+"/auth/github/callback")
	params.Set("scope", "read:user user:email")
	params.Set("state", state)
	authorizeURL := a.github.AuthorizeBaseURL() + "?" + params.Encode()
	return &GitHubOAuthAuthorizeResult{
		AuthorizeURL: authorizeURL,
		State:        state,
	}, nil
}

// CompleteGitHubOAuthCallback 校验一次性 state，使用解密后的 Secret 换取令牌并完成站内登录。
func (a *Authenticator) CompleteGitHubOAuthCallback(ctx context.Context, origin, code, state string) (*GitHubOAuthCallbackResult, error) {
	trimmedCode := strings.TrimSpace(code)
	trimmedState := strings.TrimSpace(state)
	if trimmedCode == "" || trimmedState == "" {
		return nil, &InputError{Status: 400, Message: "缺少授权码或状态参数，请重新发起登录"}
	}
	cfg, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || gitHubMode(cfg) != "oauth" {
		return nil, &InputError{Status: 400, Message: "站点尚未启用 GitHub Web OAuth 登录"}
	}
	redirectPath, err := a.sessions.ConsumeOAuthState(ctx, trimmedState)
	if err != nil {
		return nil, &InputError{Status: 400, Message: "登录状态无效或已过期，请返回登录页重试"}
	}

	clientSecret, err := a.cipher.Decrypt(cfg.EncryptedClientSecret)
	if err != nil {
		return nil, fmt.Errorf("解密 GitHub Client Secret 失败: %w", err)
	}
	redirectURI := strings.TrimRight(origin, "/") + "/auth/github/callback"
	tok, err := a.github.ExchangeOAuthCode(ctx, cfg.ClientID, clientSecret, trimmedCode, redirectURI)
	if err != nil {
		return nil, err
	}
	if tok.Error != "" || tok.AccessToken == "" {
		msg := tok.ErrorDescription
		if msg == "" {
			msg = tok.Error
		}
		if msg == "" {
			msg = "换取 GitHub 访问令牌失败"
		}
		return nil, &InputError{Status: 400, Message: msg}
	}

	ghUser, err := a.github.FetchUser(ctx, tok.AccessToken)
	if err != nil {
		return nil, err
	}
	login, err := a.loginWithGitHubUser(ctx, ghUser)
	if err != nil {
		return nil, err
	}
	return &GitHubOAuthCallbackResult{
		Login:        *login,
		RedirectPath: SafeRedirectPath(redirectPath),
	}, nil
}

func (a *Authenticator) loginWithGitHubUser(ctx context.Context, ghUser *GitHubUser) (*LoginResult, error) {
	user, err := a.users.FindByIdentity(ctx, "github", ghUser.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	if user == nil && ghUser.Email != "" && ghUser.EmailVerified {
		existing, findErr := a.users.FindByEmail(ctx, strings.ToLower(ghUser.Email))
		if findErr != nil && !errors.Is(findErr, store.ErrNotFound) {
			return nil, findErr
		}
		if existing != nil {
			if linkErr := a.users.LinkIdentity(ctx, &model.UserIdentity{
				UserID:        existing.ID,
				Provider:      "github",
				ExternalID:    ghUser.ID,
				ExternalLogin: ghUser.Login,
			}); linkErr != nil && !errors.Is(linkErr, store.ErrConflict) {
				return nil, linkErr
			}
			user = existing
		}
	}

	if user == nil {
		created, createErr := a.createUserForGitHub(ctx, ghUser)
		if createErr != nil {
			return nil, createErr
		}
		user = created
	}

	token, err := a.sessions.CreateSession(ctx, user.ID, a.sessionTTL)
	if err != nil {
		return nil, err
	}
	return &LoginResult{
		Token: token,
		User:  ToUserView(user),
	}, nil
}

func (a *Authenticator) createUserForGitHub(ctx context.Context, ghUser *GitHubUser) (*model.User, error) {
	baseUsername := strings.TrimSpace(ghUser.Login)
	if baseUsername == "" {
		baseUsername = "github-" + ghUser.ID
	}
	if len(baseUsername) > 54 {
		baseUsername = baseUsername[:54]
	}

	// 仅使用已验证邮箱；未验证邮箱或已有同名未绑定账号碰撞时降级使用 noreply 占位邮箱
	email := ""
	if ghUser.EmailVerified && ghUser.Email != "" {
		email = strings.ToLower(strings.TrimSpace(ghUser.Email))
	}
	if email == "" {
		email = fmt.Sprintf("%s+%s@users.noreply.github.com", ghUser.ID, baseUsername)
	} else {
		if existing, err := a.users.FindByEmail(ctx, email); err == nil && existing != nil {
			email = fmt.Sprintf("%s+%s@users.noreply.github.com", ghUser.ID, baseUsername)
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}

	candidate := baseUsername
	for attempt := 0; attempt < 50; attempt++ {
		if attempt > 0 {
			candidate = fmt.Sprintf("%s-%d", baseUsername, attempt+1)
		}
		user := &model.User{
			Username:           candidate,
			Email:              email,
			PasswordHash:       "",
			DisplayName:        ghUser.Name,
			AvatarURL:          ghUser.AvatarURL,
			PrimaryLanguage:    "zh_cn",
			SecondaryLanguages: model.StringSlice{},
		}
		identity := &model.UserIdentity{
			Provider:      "github",
			ExternalID:    ghUser.ID,
			ExternalLogin: ghUser.Login,
		}
		err := a.users.CreateWithIdentity(ctx, user, identity)
		if err == nil {
			return user, nil
		}
		if !errors.Is(err, store.ErrConflict) {
			return nil, err
		}
	}
	return nil, &InputError{Status: 409, Message: "自动分配 GitHub 本地用户名失败"}
}
