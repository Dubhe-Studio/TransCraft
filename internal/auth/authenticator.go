package auth

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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

	maxPendingSignupAttempts = 5
)

var (
	// ErrAccountArchived 表示用户账号已被管理员归档，不再允许登录或维持会话。
	ErrAccountArchived = errors.New("账号已归档")
	// ErrAccountDisabled 表示用户账号已被管理员禁用，暂时无法登录或访问受保护接口。
	ErrAccountDisabled = errors.New("账号已禁用")
)

// InputError 表示因参数非法、认证失败或状态失效导致的预期业务错误，携带目标 HTTP 状态码。
type InputError struct {
	Status  int
	Message string
}

func (e *InputError) Error() string {
	return e.Message
}

// GitHubBindingView 描述当前账号已绑定的 GitHub 外部身份摘要。
type GitHubBindingView struct {
	ExternalID string `json:"externalId"`
	Login      string `json:"login"`
	AvatarURL  string `json:"avatarUrl"`
}

// UserView 为返回给前端的当前登录用户摘要结构，字段名与前端 TypeScript 契约一致。
type UserView struct {
	ID                 uint64             `json:"id"`
	Username           string             `json:"username"`
	Email              string             `json:"email"`
	EmailBound         bool               `json:"emailBound"`
	HasPassword        bool               `json:"hasPassword"`
	GitHub             *GitHubBindingView `json:"github"`
	DisplayName        string             `json:"displayName"`
	AvatarURL          string             `json:"avatarUrl"`
	Role               string             `json:"role"`
	PrimaryLanguage    string             `json:"primaryLanguage"`
	SecondaryLanguages []string           `json:"secondaryLanguages"`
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

// BindEmailInput 封装已登录用户绑定或更换邮箱时所需的校验参数与可选初始登录密码。
type BindEmailInput struct {
	Email     string `json:"email"`
	EmailCode string `json:"emailCode"`
	Password  string `json:"password"`
}

// ResetPasswordInput 封装通过邮箱验证码重置或首次设置本地密码的请求参数。
type ResetPasswordInput struct {
	Email       string `json:"email"`
	EmailCode   string `json:"emailCode"`
	NewPassword string `json:"newPassword"`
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

// GitHubDevicePollResult 返回单次设备授权轮询结果，授权成功时附带站内登录会话，需核销邀请码时返回 InviteToken。
type GitHubDevicePollResult struct {
	Status      string       `json:"status"`
	Interval    int          `json:"interval,omitempty"`
	Login       *LoginResult `json:"login,omitempty"`
	InviteToken string       `json:"inviteToken,omitempty"`
	GitHubLogin string       `json:"githubLogin,omitempty"`
}

// GitHubDeviceBindPollResult 返回设备授权绑定流程的单次轮询结果，成功时附带更新后的当前用户视图。
type GitHubDeviceBindPollResult struct {
	Status   string    `json:"status"`
	Interval int       `json:"interval,omitempty"`
	User     *UserView `json:"user,omitempty"`
}

// GitHubOAuthAuthorizeResult 返回网页开放授权跳转地址与防伪 state。
type GitHubOAuthAuthorizeResult struct {
	AuthorizeURL string `json:"authorizeUrl"`
	State        string `json:"state"`
}

// GitHubOAuthCallbackResult 返回网页开放授权兑换后的动作类型（login/bind/invite_required）、会话或临时建号凭证与安全回跳路径。
type GitHubOAuthCallbackResult struct {
	Action       string      `json:"action"`
	Login        LoginResult `json:"login"`
	RedirectPath string      `json:"redirectPath"`
	InviteToken  string      `json:"inviteToken,omitempty"`
	GitHubLogin  string      `json:"githubLogin,omitempty"`
}

type storedGitHubConfig struct {
	Enabled               bool   `json:"enabled"`
	ClientID              string `json:"clientId"`
	EncryptedClientSecret string `json:"encryptedClientSecret"`
}

type pendingGitHubSignupPayload struct {
	User GitHubUser `json:"user"`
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

// IsPlaceholderEmail 判断邮箱是否为第三方登录或迁移生成的占位地址（尚未绑定真实可用邮箱）。
func IsPlaceholderEmail(email string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(email))
	if trimmed == "" {
		return true
	}
	return strings.HasSuffix(trimmed, "@users.noreply.github.com") ||
		strings.HasSuffix(trimmed, "@migrated.transcraft.local")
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
		Email:              user.Email,
		EmailBound:         !IsPlaceholderEmail(user.Email),
		HasPassword:        user.PasswordHash != "",
		GitHub:             nil,
		DisplayName:        user.DisplayName,
		AvatarURL:          user.AvatarURL,
		Role:               user.Role,
		PrimaryLanguage:    user.PrimaryLanguage,
		SecondaryLanguages: secondary,
	}
}

func applyGitHubBinding(view *UserView, ident model.UserIdentity) {
	ghAvatar := model.GitHubAvatarURL(ident.ExternalID, ident.ExternalAvatarURL)
	view.GitHub = &GitHubBindingView{
		ExternalID: ident.ExternalID,
		Login:      ident.ExternalLogin,
		AvatarURL:  ghAvatar,
	}
	view.AvatarURL = model.ResolveAvatarURL(view.AvatarURL, ident.ExternalID, ident.ExternalAvatarURL)
}

// BuildUserView 组装包含外部身份绑定状态的完整当前用户视图。
func (a *Authenticator) BuildUserView(ctx context.Context, user *model.User) (UserView, error) {
	view := ToUserView(user)
	ident, err := a.users.FindIdentityByUser(ctx, user.ID, "github")
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return view, nil
		}
		return UserView{}, err
	}
	applyGitHubBinding(&view, *ident)
	return view, nil
}

// BuildUserViews 批量组装用户视图并附带 GitHub 绑定状态，避免管理列表产生 N+1 查询。
func (a *Authenticator) BuildUserViews(ctx context.Context, users []model.User) ([]UserView, error) {
	idents, err := a.users.ListIdentitiesByProvider(ctx, "github")
	if err != nil {
		return nil, err
	}
	byUser := make(map[uint64]model.UserIdentity, len(idents))
	for i := range idents {
		byUser[idents[i].UserID] = idents[i]
	}
	views := make([]UserView, 0, len(users))
	for i := range users {
		view := ToUserView(&users[i])
		if ident, ok := byUser[users[i].ID]; ok {
			applyGitHubBinding(&view, ident)
		}
		views = append(views, view)
	}
	return views, nil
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
	view, err := a.BuildUserView(ctx, user)
	if err != nil {
		return nil, err
	}
	return &LoginResult{
		Token: token,
		User:  view,
	}, nil
}

func ensureUserActiveForLogin(user *model.User) error {
	if user.ArchivedAt != nil {
		return &InputError{Status: 403, Message: "该账号已归档，无法登录"}
	}
	if user.Disabled {
		return &InputError{Status: 403, Message: "该账号已被禁用，请联系管理员"}
	}
	return nil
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
	if err := ensureUserActiveForLogin(user); err != nil {
		return nil, err
	}
	if user.PasswordHash == "" {
		return nil, &InputError{Status: 400, Message: "该账号尚未设置本地密码，请使用 GitHub 登录或通过邮箱验证码设置密码"}
	}
	if !VerifyPassword(password, user.PasswordHash) {
		return nil, &InputError{Status: 401, Message: "账号或密码错误"}
	}
	token, err := a.sessions.CreateSession(ctx, user.ID, a.sessionTTL)
	if err != nil {
		return nil, err
	}
	view, err := a.BuildUserView(ctx, user)
	if err != nil {
		return nil, err
	}
	return &LoginResult{
		Token: token,
		User:  view,
	}, nil
}

func bindEmailCodeKey(userID uint64, email string) string {
	return fmt.Sprintf("bind:%d:%s", userID, email)
}

func resetPasswordCodeKey(email string) string {
	return "reset:" + email
}

// SendPasswordResetCode 向绑定了真实邮箱的活跃账号发送一次性密码重置/首次设置验证码。
func (a *Authenticator) SendPasswordResetCode(ctx context.Context, rawEmail string) error {
	email, err := validateEmailAddress(rawEmail)
	if err != nil {
		return err
	}
	if IsPlaceholderEmail(email) {
		return &InputError{Status: 400, Message: "系统占位邮箱不支持通过验证码设置密码，请使用 GitHub 登录或联系管理员"}
	}
	user, err := a.users.FindByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &InputError{Status: 404, Message: "该邮箱尚未绑定任何站内账号"}
		}
		return err
	}
	if user.ArchivedAt != nil {
		return &InputError{Status: 403, Message: "该账号已归档，无法重置密码"}
	}
	if user.Disabled {
		return &InputError{Status: 403, Message: "该账号已被禁用，无法重置密码"}
	}
	code, err := generateSixDigitCode()
	if err != nil {
		return err
	}
	if err := a.sessions.SaveEmailCode(ctx, resetPasswordCodeKey(email), code, emailCodeTTL); err != nil {
		return fmt.Errorf("保存密码重置验证码失败: %w", err)
	}
	if err := a.sender.SendEmailCode(ctx, email, code); err != nil {
		return fmt.Errorf("发送密码重置验证码失败: %w", err)
	}
	return nil
}

// ResetPassword 校验邮箱验证码后更新账号口令哈希，并立即吊销该账号的所有存量会话。
func (a *Authenticator) ResetPassword(ctx context.Context, input ResetPasswordInput) error {
	email, err := validateEmailAddress(input.Email)
	if err != nil {
		return err
	}
	if IsPlaceholderEmail(email) {
		return &InputError{Status: 400, Message: "系统占位邮箱不支持通过验证码设置密码，请使用 GitHub 登录或联系管理员"}
	}
	if len(input.NewPassword) < 6 {
		return &InputError{Status: 400, Message: "新密码长度至少为 6 位"}
	}
	if strings.TrimSpace(input.EmailCode) == "" {
		return &InputError{Status: 400, Message: "请填写邮箱验证码"}
	}
	user, err := a.users.FindByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &InputError{Status: 404, Message: "该邮箱尚未绑定任何站内账号"}
		}
		return err
	}
	if user.ArchivedAt != nil {
		return &InputError{Status: 403, Message: "该账号已归档，无法重置密码"}
	}
	if user.Disabled {
		return &InputError{Status: 403, Message: "该账号已被禁用，无法重置密码"}
	}
	ok, err := a.sessions.VerifyAndConsumeEmailCode(ctx, resetPasswordCodeKey(email), input.EmailCode)
	if err != nil {
		return fmt.Errorf("校验密码重置验证码失败: %w", err)
	}
	if !ok {
		return &InputError{Status: 400, Message: "邮箱验证码无效或已过期"}
	}
	hash, err := HashPassword(input.NewPassword)
	if err != nil {
		return err
	}
	if err := a.users.UpdatePasswordHash(ctx, user.ID, hash); err != nil {
		return err
	}
	return a.sessions.DeleteUserSessions(ctx, user.ID, "")
}

// SendBindEmailCode 向待绑定的真实邮箱发送一次性验证码，并将状态绑定到当前用户 ID。
func (a *Authenticator) SendBindEmailCode(ctx context.Context, userID uint64, rawEmail string) error {
	email, err := validateEmailAddress(rawEmail)
	if err != nil {
		return err
	}
	if IsPlaceholderEmail(email) {
		return &InputError{Status: 400, Message: "不能绑定系统占位邮箱地址"}
	}
	existing, err := a.users.FindByEmail(ctx, email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if existing != nil && existing.ID != userID {
		return &InputError{Status: 409, Message: "该邮箱已被其他账号使用"}
	}
	code, err := generateSixDigitCode()
	if err != nil {
		return err
	}
	if err := a.sessions.SaveEmailCode(ctx, bindEmailCodeKey(userID, email), code, emailCodeTTL); err != nil {
		return fmt.Errorf("保存邮箱绑定验证码失败: %w", err)
	}
	if err := a.sender.SendEmailCode(ctx, email, code); err != nil {
		return fmt.Errorf("发送邮箱绑定验证码失败: %w", err)
	}
	return nil
}

// BindEmail 校验邮箱验证码后更新当前用户邮箱，并按需设置初始登录密码。
func (a *Authenticator) BindEmail(ctx context.Context, userID uint64, currentToken string, input BindEmailInput) (*UserView, error) {
	email, err := validateEmailAddress(input.Email)
	if err != nil {
		return nil, err
	}
	if IsPlaceholderEmail(email) {
		return nil, &InputError{Status: 400, Message: "不能绑定系统占位邮箱地址"}
	}
	if strings.TrimSpace(input.EmailCode) == "" {
		return nil, &InputError{Status: 400, Message: "请填写邮箱验证码"}
	}

	var passwordHash string
	if input.Password != "" {
		if len(input.Password) < 6 {
			return nil, &InputError{Status: 400, Message: "登录密码长度至少为 6 位"}
		}
		existing, err := a.users.FindByID(ctx, userID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, &InputError{Status: 404, Message: "用户不存在"}
			}
			return nil, err
		}
		if existing.PasswordHash != "" {
			return nil, &InputError{Status: 400, Message: "当前账号已设置密码，请前往安全设置使用原密码修改"}
		}
		hash, err := HashPassword(input.Password)
		if err != nil {
			return nil, err
		}
		passwordHash = hash
	}

	ok, err := a.sessions.VerifyAndConsumeEmailCode(ctx, bindEmailCodeKey(userID, email), input.EmailCode)
	if err != nil {
		return nil, fmt.Errorf("校验邮箱绑定验证码失败: %w", err)
	}
	if !ok {
		return nil, &InputError{Status: 400, Message: "邮箱验证码无效或已过期"}
	}

	updated, err := a.users.UpdateEmailAndPassword(ctx, userID, email, passwordHash)
	if err != nil {
		if errors.Is(err, store.ErrPasswordAlreadySet) {
			return nil, &InputError{Status: 400, Message: "当前账号已设置密码，请前往安全设置使用原密码修改"}
		}
		if errors.Is(err, store.ErrConflict) {
			return nil, &InputError{Status: 409, Message: "该邮箱已被其他账号使用"}
		}
		if errors.Is(err, store.ErrNotFound) {
			return nil, &InputError{Status: 404, Message: "用户不存在"}
		}
		return nil, err
	}
	if passwordHash != "" {
		if err := a.sessions.DeleteUserSessions(ctx, userID, currentToken); err != nil {
			return nil, err
		}
	}
	view, err := a.BuildUserView(ctx, updated)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

// ResolveSession 根据 Bearer 令牌读取当前有效用户信息，并拦截已归档或已禁用账号。
func (a *Authenticator) ResolveSession(ctx context.Context, token string) (*model.User, error) {
	uid, err := a.sessions.GetSessionUserID(ctx, token)
	if err != nil {
		return nil, err
	}
	user, err := a.users.FindByID(ctx, uid)
	if err != nil {
		return nil, err
	}
	if user.ArchivedAt != nil {
		return nil, ErrAccountArchived
	}
	if user.Disabled {
		return nil, ErrAccountDisabled
	}
	return user, nil
}

// RevokeUserSessions 吊销指定用户的全部存量会话令牌。
func (a *Authenticator) RevokeUserSessions(ctx context.Context, userID uint64) error {
	return a.sessions.DeleteUserSessions(ctx, userID, "")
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
		login, inviteToken, err := a.loginWithGitHubUser(ctx, ghUser)
		if err != nil {
			return nil, err
		}
		if inviteToken != "" {
			return &GitHubDevicePollResult{
				Status:      "invite_required",
				InviteToken: inviteToken,
				GitHubLogin: ghUser.Login,
			}, nil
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

type oauthStatePayload struct {
	Purpose      string `json:"purpose"`
	UserID       uint64 `json:"userId,omitempty"`
	RedirectPath string `json:"redirectPath"`
}

func encodeOAuthStatePayload(payload oauthStatePayload) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func decodeOAuthStatePayload(raw string) (oauthStatePayload, error) {
	var payload oauthStatePayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		log.Printf("[auth] 解析 GitHub OAuth 状态载荷失败: %v", err)
		return oauthStatePayload{}, err
	}
	if payload.Purpose != "login" && payload.Purpose != "bind" {
		err := fmt.Errorf("不支持的 OAuth 授权用途: %q", payload.Purpose)
		log.Printf("[auth] %v", err)
		return oauthStatePayload{}, err
	}
	return payload, nil
}

// StartBindGitHubDeviceFlow 为已登录用户申请绑定用的 GitHub 设备流核验码。
func (a *Authenticator) StartBindGitHubDeviceFlow(ctx context.Context, userID uint64) (*GitHubDeviceStart, error) {
	cfg, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, &InputError{Status: 400, Message: "站点尚未启用 GitHub 登录"}
	}
	if gitHubMode(cfg) != "device_flow" {
		return nil, &InputError{Status: 400, Message: "当前已配置 Client Secret，请使用 Web OAuth 完成绑定"}
	}
	ident, err := a.users.FindIdentityByUser(ctx, userID, "github")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if ident != nil {
		return nil, &InputError{Status: 409, Message: "当前账号已绑定 GitHub 账号，如需更换请先解除绑定"}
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

// PollBindGitHubDeviceFlow 轮询设备授权结果，并在确认后将 GitHub 身份绑定到当前登录账号。
func (a *Authenticator) PollBindGitHubDeviceFlow(ctx context.Context, userID uint64, deviceCode string) (*GitHubDeviceBindPollResult, error) {
	code := strings.TrimSpace(deviceCode)
	if code == "" {
		return nil, &InputError{Status: 400, Message: "缺少设备授权码"}
	}
	cfg, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || gitHubMode(cfg) != "device_flow" {
		return nil, &InputError{Status: 400, Message: "当前未启用 GitHub 设备授权"}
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
		view, err := a.bindGitHubUser(ctx, userID, ghUser)
		if err != nil {
			return nil, err
		}
		return &GitHubDeviceBindPollResult{
			Status: "authorized",
			User:   view,
		}, nil
	case "authorization_pending":
		return &GitHubDeviceBindPollResult{Status: "pending", Interval: tok.Interval}, nil
	case "slow_down":
		return &GitHubDeviceBindPollResult{Status: "slow_down", Interval: tok.Interval}, nil
	case "expired_token":
		return &GitHubDeviceBindPollResult{Status: "expired"}, nil
	case "access_denied":
		return &GitHubDeviceBindPollResult{Status: "denied"}, nil
	default:
		msg := tok.ErrorDescription
		if msg == "" {
			msg = tok.Error
		}
		return nil, &InputError{Status: 400, Message: "GitHub 授权失败: " + msg}
	}
}

func (a *Authenticator) startGitHubOAuth(ctx context.Context, origin string, payload oauthStatePayload) (*GitHubOAuthAuthorizeResult, error) {
	cfg, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || gitHubMode(cfg) != "oauth" {
		return nil, &InputError{Status: 400, Message: "当前未配置 Client Secret，无法使用 Web OAuth"}
	}
	state, err := randomHexToken(16)
	if err != nil {
		return nil, err
	}
	payload.RedirectPath = SafeRedirectPath(payload.RedirectPath)
	encoded, err := encodeOAuthStatePayload(payload)
	if err != nil {
		return nil, err
	}
	if err := a.sessions.SaveOAuthState(ctx, state, encoded, oauthStateTTL); err != nil {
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

// StartGitHubOAuthAuthorize 签发一次性 state 并构造跳转 GitHub 网页授权的地址。
func (a *Authenticator) StartGitHubOAuthAuthorize(ctx context.Context, origin, rawRedirect string) (*GitHubOAuthAuthorizeResult, error) {
	return a.startGitHubOAuth(ctx, origin, oauthStatePayload{
		Purpose:      "login",
		RedirectPath: rawRedirect,
	})
}

// StartBindGitHubOAuthAuthorize 为当前登录用户签发绑定专用 state 并返回 GitHub 授权地址。
func (a *Authenticator) StartBindGitHubOAuthAuthorize(ctx context.Context, userID uint64, origin, rawRedirect string) (*GitHubOAuthAuthorizeResult, error) {
	ident, err := a.users.FindIdentityByUser(ctx, userID, "github")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if ident != nil {
		return nil, &InputError{Status: 409, Message: "当前账号已绑定 GitHub 账号，如需更换请先解除绑定"}
	}
	if strings.TrimSpace(rawRedirect) == "" {
		rawRedirect = "/settings"
	}
	return a.startGitHubOAuth(ctx, origin, oauthStatePayload{
		Purpose:      "bind",
		UserID:       userID,
		RedirectPath: rawRedirect,
	})
}

// CompleteGitHubOAuthCallback 校验一次性 state，使用解密后的 Secret 换取令牌并完成登录或账号绑定。
func (a *Authenticator) CompleteGitHubOAuthCallback(ctx context.Context, origin, code, state string, sessionUserID uint64) (*GitHubOAuthCallbackResult, error) {
	trimmedCode := strings.TrimSpace(code)
	trimmedState := strings.TrimSpace(state)
	if trimmedCode == "" || trimmedState == "" {
		return nil, &InputError{Status: 400, Message: "缺少授权码或状态参数，请重新发起授权"}
	}
	cfg, err := a.loadStoredGitHubConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || gitHubMode(cfg) != "oauth" {
		return nil, &InputError{Status: 400, Message: "站点尚未启用 GitHub Web OAuth 登录"}
	}
	rawPayload, err := a.sessions.ConsumeOAuthState(ctx, trimmedState)
	if err != nil {
		return nil, &InputError{Status: 400, Message: "授权状态无效或已过期，请返回重试"}
	}
	payload, err := decodeOAuthStatePayload(rawPayload)
	if err != nil {
		return nil, &InputError{Status: 400, Message: "授权状态无效或已过期，请返回重试"}
	}
	if payload.Purpose == "bind" {
		// 校验回调发起方与当前会话属于同一用户，防止 OAuth 绑定跨站请求伪造
		if sessionUserID == 0 || sessionUserID != payload.UserID {
			return nil, &InputError{Status: 403, Message: "当前登录账号与发起绑定的账号不一致，请返回设置页重试"}
		}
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

	if payload.Purpose == "bind" {
		view, err := a.bindGitHubUser(ctx, payload.UserID, ghUser)
		if err != nil {
			return nil, err
		}
		return &GitHubOAuthCallbackResult{
			Action:       "bind",
			Login:        LoginResult{User: *view},
			RedirectPath: SafeRedirectPath(payload.RedirectPath),
		}, nil
	}

	login, inviteToken, err := a.loginWithGitHubUser(ctx, ghUser)
	if err != nil {
		return nil, err
	}
	if inviteToken != "" {
		return &GitHubOAuthCallbackResult{
			Action:       "invite_required",
			RedirectPath: SafeRedirectPath(payload.RedirectPath),
			InviteToken:  inviteToken,
			GitHubLogin:  ghUser.Login,
		}, nil
	}
	return &GitHubOAuthCallbackResult{
		Action:       "login",
		Login:        *login,
		RedirectPath: SafeRedirectPath(payload.RedirectPath),
	}, nil
}

func (a *Authenticator) bindGitHubUser(ctx context.Context, userID uint64, ghUser *GitHubUser) (*UserView, error) {
	owner, err := a.users.FindByIdentity(ctx, "github", ghUser.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if owner != nil && owner.ID != userID {
		return nil, &InputError{Status: 409, Message: "该 GitHub 账号已绑定到其他站内账号"}
	}

	ident, err := a.users.FindIdentityByUser(ctx, userID, "github")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if ident != nil && ident.ExternalID != ghUser.ID {
		return nil, &InputError{Status: 409, Message: "当前账号已绑定其他 GitHub 账号，请先解除绑定"}
	}
	ghAvatar := strings.TrimSpace(ghUser.AvatarURL)
	if ident == nil {
		if linkErr := a.users.LinkIdentity(ctx, &model.UserIdentity{
			UserID:            userID,
			Provider:          "github",
			ExternalID:        ghUser.ID,
			ExternalLogin:     ghUser.Login,
			ExternalAvatarURL: ghAvatar,
		}); linkErr != nil {
			if errors.Is(linkErr, store.ErrConflict) {
				return nil, &InputError{Status: 409, Message: "该 GitHub 账号或当前账号已存在冲突绑定"}
			}
			return nil, linkErr
		}
	} else if ident.ExternalLogin != ghUser.Login || ident.ExternalAvatarURL != ghAvatar {
		if updateErr := a.users.UpdateIdentity(ctx, userID, "github", ghUser.Login, ghAvatar); updateErr != nil {
			return nil, updateErr
		}
	}

	user, err := a.users.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, &InputError{Status: 404, Message: "用户不存在"}
		}
		return nil, err
	}
	view, err := a.BuildUserView(ctx, user)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

// UnbindGitHub 解除当前账号的 GitHub 绑定；为防锁死账号，要求账号必须已绑定真实邮箱并设置本地密码。
func (a *Authenticator) UnbindGitHub(ctx context.Context, userID uint64) (*UserView, error) {
	user, err := a.users.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, &InputError{Status: 404, Message: "用户不存在"}
		}
		return nil, err
	}
	if _, err := a.users.FindIdentityByUser(ctx, userID, "github"); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, &InputError{Status: 400, Message: "当前账号尚未绑定 GitHub"}
		}
		return nil, err
	}
	if IsPlaceholderEmail(user.Email) || user.PasswordHash == "" {
		return nil, &InputError{Status: 400, Message: "请先绑定邮箱并设置登录密码后再解绑 GitHub，避免账号无法登录"}
	}
	if err := a.users.UnlinkIdentity(ctx, userID, "github"); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, &InputError{Status: 400, Message: "当前账号尚未绑定 GitHub"}
		}
		return nil, err
	}
	view, err := a.BuildUserView(ctx, user)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

func (a *Authenticator) findAndLinkExistingGitHubUser(ctx context.Context, ghUser *GitHubUser) (*model.User, error) {
	user, err := a.users.FindByIdentity(ctx, "github", ghUser.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	ghAvatar := strings.TrimSpace(ghUser.AvatarURL)
	if user != nil {
		if activeErr := ensureUserActiveForLogin(user); activeErr != nil {
			return nil, activeErr
		}
		if updateErr := a.users.UpdateIdentity(ctx, user.ID, "github", ghUser.Login, ghAvatar); updateErr != nil && !errors.Is(updateErr, store.ErrNotFound) {
			return nil, updateErr
		}
		return user, nil
	}

	if ghUser.Email != "" && ghUser.EmailVerified {
		existing, findErr := a.users.FindByEmail(ctx, strings.ToLower(ghUser.Email))
		if findErr != nil && !errors.Is(findErr, store.ErrNotFound) {
			return nil, findErr
		}
		if existing != nil {
			if activeErr := ensureUserActiveForLogin(existing); activeErr != nil {
				return nil, activeErr
			}
			boundIdent, idErr := a.users.FindIdentityByUser(ctx, existing.ID, "github")
			if idErr != nil && !errors.Is(idErr, store.ErrNotFound) {
				return nil, idErr
			}
			if boundIdent != nil && boundIdent.ExternalID != ghUser.ID {
				return nil, &InputError{Status: 409, Message: "该邮箱对应的账号已绑定其他 GitHub 账号，请使用原方式登录后在个人资料中调整绑定"}
			}
			if boundIdent == nil {
				if linkErr := a.users.LinkIdentity(ctx, &model.UserIdentity{
					UserID:            existing.ID,
					Provider:          "github",
					ExternalID:        ghUser.ID,
					ExternalLogin:     ghUser.Login,
					ExternalAvatarURL: ghAvatar,
				}); linkErr != nil {
					if errors.Is(linkErr, store.ErrConflict) {
						return nil, &InputError{Status: 409, Message: "该 GitHub 账号或邮箱已绑定其他站内账号"}
					}
					return nil, linkErr
				}
			} else if boundIdent.ExternalLogin != ghUser.Login || boundIdent.ExternalAvatarURL != ghAvatar {
				if updateErr := a.users.UpdateIdentity(ctx, existing.ID, "github", ghUser.Login, ghAvatar); updateErr != nil {
					return nil, updateErr
				}
			}
			return existing, nil
		}
	}
	return nil, nil
}

func (a *Authenticator) issueLoginResult(ctx context.Context, user *model.User) (*LoginResult, error) {
	token, err := a.sessions.CreateSession(ctx, user.ID, a.sessionTTL)
	if err != nil {
		return nil, err
	}
	view, err := a.BuildUserView(ctx, user)
	if err != nil {
		return nil, err
	}
	return &LoginResult{
		Token: token,
		User:  view,
	}, nil
}

func (a *Authenticator) loginWithGitHubUser(ctx context.Context, ghUser *GitHubUser) (*LoginResult, string, error) {
	user, err := a.findAndLinkExistingGitHubUser(ctx, ghUser)
	if err != nil {
		return nil, "", err
	}
	if user == nil {
		requireInvite, cfgErr := a.RegisterInviteRequired(ctx)
		if cfgErr != nil {
			return nil, "", cfgErr
		}
		total, cntErr := a.users.Count(ctx)
		if cntErr != nil {
			return nil, "", cntErr
		}
		if requireInvite && total > 0 {
			inviteToken, tokErr := randomHexToken(24)
			if tokErr != nil {
				return nil, "", tokErr
			}
			payloadBytes, mErr := json.Marshal(pendingGitHubSignupPayload{User: *ghUser})
			if mErr != nil {
				return nil, "", mErr
			}
			if saveErr := a.sessions.SavePendingGitHubSignup(ctx, inviteToken, string(payloadBytes), oauthStateTTL); saveErr != nil {
				return nil, "", fmt.Errorf("保存 GitHub 临时注册状态失败: %w", saveErr)
			}
			return nil, inviteToken, nil
		}
		created, createErr := a.createUserForGitHub(ctx, ghUser, "", false)
		if createErr != nil {
			return nil, "", createErr
		}
		user = created
	}

	res, err := a.issueLoginResult(ctx, user)
	if err != nil {
		return nil, "", err
	}
	return res, "", nil
}

// CompleteGitHubSignup 校验临时授权凭证并原子消费邀请码，完成首次 GitHub 登录的用户注册与登录。
func (a *Authenticator) CompleteGitHubSignup(ctx context.Context, inviteToken, inviteCode string) (*LoginResult, error) {
	token := strings.TrimSpace(inviteToken)
	if token == "" {
		return nil, &InputError{Status: 400, Message: "缺少 GitHub 临时授权凭证，请重新使用 GitHub 登录"}
	}
	raw, err := a.sessions.GetPendingGitHubSignup(ctx, token)
	if err != nil {
		if errors.Is(err, ErrInvalidState) {
			return nil, &InputError{Status: 400, Message: "GitHub 授权已过期或已失效，请重新使用 GitHub 登录"}
		}
		return nil, err
	}
	var payload pendingGitHubSignupPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		log.Printf("[auth] 解析 GitHub 临时注册载荷失败: %v", err)
		return nil, &InputError{Status: 400, Message: "GitHub 临时授权状态无效，请重新登录"}
	}

	existing, err := a.findAndLinkExistingGitHubUser(ctx, &payload.User)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		if delErr := a.sessions.DeletePendingGitHubSignup(ctx, token); delErr != nil {
			log.Printf("[auth] 清理存量用户临时注册凭证失败: %v", delErr)
		}
		return a.issueLoginResult(ctx, existing)
	}

	requireInvite, err := a.RegisterInviteRequired(ctx)
	if err != nil {
		return nil, err
	}
	total, err := a.users.Count(ctx)
	if err != nil {
		return nil, err
	}
	needInvite := requireInvite && total > 0
	if needInvite && strings.TrimSpace(inviteCode) == "" {
		return nil, &InputError{Status: 400, Message: "当前站点已开启邀请码注册，请填写邀请码"}
	}

	created, err := a.createUserForGitHub(ctx, &payload.User, inviteCode, needInvite)
	if err != nil {
		if errors.Is(err, store.ErrInvalidInvite) {
			invalidated, recErr := a.sessions.RecordPendingGitHubSignupFailure(ctx, token, maxPendingSignupAttempts, oauthStateTTL)
			if recErr != nil {
				return nil, recErr
			}
			if invalidated {
				return nil, &InputError{Status: 400, Message: "邀请码错误次数过多，请重新使用 GitHub 授权"}
			}
			return nil, &InputError{Status: 400, Message: "邀请码无效或已被使用"}
		}
		return nil, err
	}
	if delErr := a.sessions.DeletePendingGitHubSignup(ctx, token); delErr != nil {
		log.Printf("[auth] 清理已完成注册的 GitHub 临时凭证失败: %v", delErr)
	}
	return a.issueLoginResult(ctx, created)
}

func (a *Authenticator) createUserForGitHub(ctx context.Context, ghUser *GitHubUser, inviteCode string, requireInvite bool) (*model.User, error) {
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
			AvatarURL:          "",
			PrimaryLanguage:    "zh_cn",
			SecondaryLanguages: model.StringSlice{},
		}
		identity := &model.UserIdentity{
			Provider:          "github",
			ExternalID:        ghUser.ID,
			ExternalLogin:     ghUser.Login,
			ExternalAvatarURL: strings.TrimSpace(ghUser.AvatarURL),
		}
		err := a.users.CreateWithIdentityAndInvite(ctx, user, identity, inviteCode, requireInvite)
		if err == nil {
			return user, nil
		}
		if !errors.Is(err, store.ErrConflict) {
			return nil, err
		}
	}
	return nil, &InputError{Status: 409, Message: "自动分配 GitHub 本地用户名失败"}
}
