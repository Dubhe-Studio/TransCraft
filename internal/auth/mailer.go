package auth

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"transcraft/internal/config"
	"transcraft/internal/secret"
	"transcraft/internal/store"
)

// SettingSMTP 存储管理后台动态配置的 SMTP 发信参数与加密口令。
const SettingSMTP = "mail.smtp"

const defaultSMTPTimeout = 20 * time.Second

// CodeSender 定义注册或绑定邮箱验证码的发送契约。
type CodeSender interface {
	// SendEmailCode 向目标邮箱投递一次性验证码。
	SendEmailCode(ctx context.Context, email, code string) error
}

// MailDeliverer 抽象底层 SMTP 邮件投递实现，便于真实发信与测试替身解耦。
type MailDeliverer interface {
	// Deliver 按指定 SMTP 连接参数向单个收件人投递纯文本邮件。
	Deliver(ctx context.Context, cfg config.SMTP, to, subject, textBody string) error
}

// Mailer 聚合验证码发送、后台 SMTP 动态配置读取更新以及测试发信能力。
type Mailer interface {
	CodeSender
	// GetAdminConfig 返回脱敏后的站点 SMTP 配置及当前生效配置来源。
	GetAdminConfig(ctx context.Context) (*SMTPAdminConfig, error)
	// UpdateAdminConfig 校验、加密口令并持久化管理后台提交的 SMTP 配置。
	UpdateAdminConfig(ctx context.Context, input SMTPConfigUpdate) (*SMTPAdminConfig, error)
	// SendTestEmail 使用表单或已保存配置发送一封测试邮件以验证连通性。
	SendTestEmail(ctx context.Context, input SMTPTestInput) error
}

// SMTPAdminConfig 为管理后台展示的脱敏 SMTP 配置视图，不回传明文密码。
type SMTPAdminConfig struct {
	Enabled     bool   `json:"enabled"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	HasPassword bool   `json:"hasPassword"`
	From        string `json:"from"`
	UseTLS      bool   `json:"useTls"`
	// Source 标明当前生效配置来源：database（后台保存）、file（启动配置文件）或 none（未启用发信）。
	Source string `json:"source"`
}

// SMTPConfigUpdate 封装管理员提交保存的 SMTP 配置参数。
type SMTPConfigUpdate struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	// Password 为 nil 或空串时保留当前已保存口令；传入非空值时将加密覆盖存储。
	Password *string `json:"password"`
	// ClearPassword 为 true 时强制清空已持久化保存的口令。
	ClearPassword bool   `json:"clearPassword"`
	From          string `json:"from"`
	UseTLS        bool   `json:"useTls"`
}

// SMTPTestInput 封装管理后台发送测试邮件时的目标地址及可选临时覆盖字段（nil 表示沿用当前生效配置）。
type SMTPTestInput struct {
	To            string  `json:"to"`
	Host          *string `json:"host"`
	Port          *int    `json:"port"`
	Username      *string `json:"username"`
	Password      *string `json:"password"`
	ClearPassword bool    `json:"clearPassword"`
	From          *string `json:"from"`
	UseTLS        *bool   `json:"useTls"`
}

type storedSMTPConfig struct {
	Enabled           bool   `json:"enabled"`
	Host              string `json:"host"`
	Port              int    `json:"port"`
	Username          string `json:"username"`
	EncryptedPassword string `json:"encryptedPassword"`
	From              string `json:"from"`
	UseTLS            bool   `json:"useTls"`
}

type smtpConfigMeta struct {
	enabled           bool
	source            string
	encryptedPassword string
	fallbackPassword  string
	hasPassword       bool
	cfg               config.SMTP
}

type smtpStageError struct {
	publicMsg string
	err       error
}

func (e *smtpStageError) Error() string {
	if e.err == nil {
		return e.publicMsg
	}
	return fmt.Sprintf("%s: %v", e.publicMsg, e.err)
}

func (e *smtpStageError) Unwrap() error {
	return e.err
}

type dynamicMailer struct {
	fallback  config.SMTP
	admin     store.AdminStore
	cipher    secret.Cipher
	deliverer MailDeliverer
}

// NewMailer 构造支持后台动态覆盖、密钥加密存储和配置文件回退的邮件发信核心组件。
func NewMailer(fallback config.SMTP, admin store.AdminStore, cipher secret.Cipher, deliverer MailDeliverer) Mailer {
	if deliverer == nil {
		deliverer = &smtpDeliverer{}
	}
	return &dynamicMailer{
		fallback:  fallback,
		admin:     admin,
		cipher:    cipher,
		deliverer: deliverer,
	}
}

func normalizeSMTPPort(port int) int {
	if port <= 0 {
		return 587
	}
	return port
}

func containsControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func isRestrictedSMTPIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast()
}

func normalizeAndValidateHost(rawHost string) (string, error) {
	host := strings.TrimSpace(rawHost)
	if len(host) > 255 {
		return "", &InputError{Status: 400, Message: "SMTP 服务器地址长度不能超过 255 字符"}
	}
	if containsControlChars(host) || strings.ContainsAny(host, " \t/\\@") {
		return "", &InputError{Status: 400, Message: "SMTP 服务器地址格式不正确，请仅填写主机名或 IP"}
	}
	if host == "" {
		return "", nil
	}
	candidate := host
	if strings.HasPrefix(candidate, "[") && strings.HasSuffix(candidate, "]") {
		candidate = candidate[1 : len(candidate)-1]
	}
	if ip := net.ParseIP(candidate); ip != nil {
		if isRestrictedSMTPIP(ip) {
			return "", &InputError{Status: 400, Message: "SMTP 服务器地址不能使用链路本地、组播或未指定 IP"}
		}
		return ip.String(), nil
	}
	if strings.Contains(host, ":") || strings.ContainsAny(host, "[]") {
		return "", &InputError{Status: 400, Message: "SMTP 服务器地址格式不正确，请仅填写主机名或 IP（端口请在端口栏设置）"}
	}
	return host, nil
}

func validateSMTPFields(enabled bool, rawHost string, rawPort int, rawUsername, rawFrom string) (string, int, string, string, error) {
	host, err := normalizeAndValidateHost(rawHost)
	if err != nil {
		return "", 0, "", "", err
	}
	username := strings.TrimSpace(rawUsername)
	from := strings.TrimSpace(rawFrom)
	port := rawPort
	if port == 0 {
		port = 587
	}
	if port < 1 || port > 65535 {
		return "", 0, "", "", &InputError{Status: 400, Message: "SMTP 端口必须在 1 到 65535 之间"}
	}
	if len(username) > 255 || len(from) > 255 {
		return "", 0, "", "", &InputError{Status: 400, Message: "SMTP 配置字段长度不能超过 255 字符"}
	}
	if containsControlChars(username) || containsControlChars(from) {
		return "", 0, "", "", &InputError{Status: 400, Message: "SMTP 配置包含非法控制字符"}
	}
	if from != "" {
		parsed, err := mail.ParseAddress(from)
		if err != nil || !strings.Contains(parsed.Address, "@") || containsControlChars(parsed.Name) || containsControlChars(parsed.Address) {
			return "", 0, "", "", &InputError{Status: 400, Message: "发件人邮箱格式不正确"}
		}
	}
	if enabled {
		if host == "" {
			return "", 0, "", "", &InputError{Status: 400, Message: "启用 SMTP 发信时必须填写服务器地址"}
		}
		effectiveFrom := from
		if effectiveFrom == "" {
			effectiveFrom = username
		}
		parsed, err := mail.ParseAddress(effectiveFrom)
		if effectiveFrom == "" || err != nil || !strings.Contains(parsed.Address, "@") || containsControlChars(parsed.Name) || containsControlChars(parsed.Address) {
			return "", 0, "", "", &InputError{Status: 400, Message: "启用 SMTP 发信时必须填写有效的发件人地址或认证用户名"}
		}
	}
	return host, port, username, from, nil
}

func scrubSMTPAuth(msg, username, password string) string {
	if password == "" {
		return msg
	}
	out := strings.ReplaceAll(msg, password, "***")
	if b64Pass := base64.StdEncoding.EncodeToString([]byte(password)); b64Pass != "" {
		out = strings.ReplaceAll(out, b64Pass, "***")
	}
	if b64Plain := base64.StdEncoding.EncodeToString([]byte("\x00" + username + "\x00" + password)); b64Plain != "" {
		out = strings.ReplaceAll(out, b64Plain, "***")
	}
	return out
}

func (m *dynamicMailer) readConfigMeta(ctx context.Context) (smtpConfigMeta, error) {
	if m.admin != nil {
		raw, found, err := m.admin.GetSetting(ctx, SettingSMTP)
		if err != nil {
			return smtpConfigMeta{}, err
		}
		if found {
			var stored storedSMTPConfig
			if err := json.Unmarshal([]byte(raw), &stored); err != nil {
				return smtpConfigMeta{}, fmt.Errorf("解析 SMTP 配置失败: %w", err)
			}
			return smtpConfigMeta{
				enabled:           stored.Enabled,
				source:            "database",
				encryptedPassword: stored.EncryptedPassword,
				hasPassword:       strings.TrimSpace(stored.EncryptedPassword) != "",
				cfg: config.SMTP{
					Host:     strings.TrimSpace(stored.Host),
					Port:     normalizeSMTPPort(stored.Port),
					Username: strings.TrimSpace(stored.Username),
					From:     strings.TrimSpace(stored.From),
					UseTLS:   stored.UseTLS,
				},
			}, nil
		}
	}

	if strings.TrimSpace(m.fallback.Host) != "" {
		cfg := m.fallback
		cfg.Host = strings.TrimSpace(cfg.Host)
		cfg.Port = normalizeSMTPPort(cfg.Port)
		cfg.Username = strings.TrimSpace(cfg.Username)
		cfg.From = strings.TrimSpace(cfg.From)
		pass := cfg.Password
		cfg.Password = ""
		return smtpConfigMeta{
			enabled:          true,
			source:           "file",
			fallbackPassword: pass,
			hasPassword:      pass != "",
			cfg:              cfg,
		}, nil
	}

	return smtpConfigMeta{
		enabled: false,
		source:  "none",
		cfg: config.SMTP{
			Port:   587,
			UseTLS: true,
		},
	}, nil
}

func (m *dynamicMailer) decryptStoredPassword(meta smtpConfigMeta) (string, error) {
	if meta.source == "database" {
		if strings.TrimSpace(meta.encryptedPassword) == "" {
			return "", nil
		}
		if m.cipher == nil {
			return "", errors.New("缺少密钥解密器，无法读取 SMTP 密码")
		}
		decrypted, err := m.cipher.Decrypt(meta.encryptedPassword)
		if err != nil {
			return "", fmt.Errorf("解密 SMTP 密码失败: %w", err)
		}
		return decrypted, nil
	}
	if meta.source == "file" {
		return meta.fallbackPassword, nil
	}
	return "", nil
}

func (m *dynamicMailer) GetAdminConfig(ctx context.Context) (*SMTPAdminConfig, error) {
	meta, err := m.readConfigMeta(ctx)
	if err != nil {
		return nil, err
	}
	return &SMTPAdminConfig{
		Enabled:     meta.enabled,
		Host:        meta.cfg.Host,
		Port:        meta.cfg.Port,
		Username:    meta.cfg.Username,
		HasPassword: meta.hasPassword,
		From:        meta.cfg.From,
		UseTLS:      meta.cfg.UseTLS,
		Source:      meta.source,
	}, nil
}

func canReuseExistingSMTPPassword(meta smtpConfigMeta, host string, port int, username string, useTLS bool) bool {
	return strings.EqualFold(host, meta.cfg.Host) &&
		username == meta.cfg.Username &&
		port == meta.cfg.Port &&
		(!meta.cfg.UseTLS || useTLS)
}

func (m *dynamicMailer) UpdateAdminConfig(ctx context.Context, input SMTPConfigUpdate) (*SMTPAdminConfig, error) {
	if m.admin == nil {
		return nil, errors.New("站点配置存储未初始化")
	}
	host, port, username, from, err := validateSMTPFields(input.Enabled, input.Host, input.Port, input.Username, input.From)
	if err != nil {
		return nil, err
	}
	current, err := m.readConfigMeta(ctx)
	if err != nil {
		return nil, err
	}

	encryptedPassword := ""
	if !input.ClearPassword {
		if input.Password != nil && *input.Password != "" {
			if m.cipher == nil {
				return nil, errors.New("缺少密钥加密器，无法保存 SMTP 密码")
			}
			encrypted, err := m.cipher.Encrypt(*input.Password)
			if err != nil {
				return nil, fmt.Errorf("加密 SMTP 密码失败: %w", err)
			}
			encryptedPassword = encrypted
		} else if current.hasPassword {
			// 修改主机、端口、用户名或降级关闭 TLS 时禁止免密复用旧密码，防止凭据被绑定或外泄到其他目标
			if host != "" && !canReuseExistingSMTPPassword(current, host, port, username, input.UseTLS) {
				return nil, &InputError{Status: 400, Message: "修改服务器地址、端口、认证用户名或关闭 TLS 时，请重新输入 SMTP 密码或先清空旧密码"}
			}
			if current.source == "database" {
				encryptedPassword = current.encryptedPassword
			} else if current.source == "file" {
				if m.cipher == nil {
					return nil, errors.New("缺少密钥加密器，无法迁移配置文件中的 SMTP 密码")
				}
				encrypted, err := m.cipher.Encrypt(current.fallbackPassword)
				if err != nil {
					return nil, fmt.Errorf("加密配置文件 SMTP 密码失败: %w", err)
				}
				encryptedPassword = encrypted
			}
		}
	}

	next := storedSMTPConfig{
		Enabled:           input.Enabled,
		Host:              host,
		Port:              port,
		Username:          username,
		EncryptedPassword: encryptedPassword,
		From:              from,
		UseTLS:            input.UseTLS,
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	if err := m.admin.SetSetting(ctx, SettingSMTP, string(raw)); err != nil {
		return nil, err
	}
	return m.GetAdminConfig(ctx)
}

func (m *dynamicMailer) SendEmailCode(ctx context.Context, email, code string) error {
	meta, err := m.readConfigMeta(ctx)
	if err != nil {
		return fmt.Errorf("读取 SMTP 配置失败: %w", err)
	}
	if !meta.enabled || strings.TrimSpace(meta.cfg.Host) == "" {
		log.Printf("[dev-email] 邮箱验证码已生成 email=%s code=%s（未启用 SMTP 发信）", email, code)
		return nil
	}
	cfg := meta.cfg
	pass, err := m.decryptStoredPassword(meta)
	if err != nil {
		return err
	}
	cfg.Password = pass

	sendCtx, cancel := context.WithTimeout(ctx, defaultSMTPTimeout)
	defer cancel()
	if err := m.deliverer.Deliver(
		sendCtx,
		cfg,
		email,
		"TransCraft 邮箱验证码",
		fmt.Sprintf("您的 TransCraft 邮箱验证码为：%s（10 分钟内有效）。", code),
	); err != nil {
		return errors.New(scrubSMTPAuth(err.Error(), cfg.Username, cfg.Password))
	}
	return nil
}

func (m *dynamicMailer) SendTestEmail(ctx context.Context, input SMTPTestInput) error {
	to, err := validateEmailAddress(input.To)
	if err != nil {
		return err
	}
	if input.Port != nil && (*input.Port < 1 || *input.Port > 65535) {
		return &InputError{Status: 400, Message: "SMTP 端口必须在 1 到 65535 之间"}
	}
	current, err := m.readConfigMeta(ctx)
	if err != nil {
		return err
	}

	merged := current.cfg
	if input.Host != nil {
		merged.Host = *input.Host
	}
	if input.Port != nil {
		merged.Port = *input.Port
	}
	if input.Username != nil {
		merged.Username = *input.Username
	}
	if input.From != nil {
		merged.From = *input.From
	}
	if input.UseTLS != nil {
		merged.UseTLS = *input.UseTLS
	}

	host, port, username, from, err := validateSMTPFields(true, merged.Host, merged.Port, merged.Username, merged.From)
	if err != nil {
		return err
	}
	merged.Host = host
	merged.Port = port
	merged.Username = username
	merged.From = from

	if input.ClearPassword {
		merged.Password = ""
	} else if input.Password != nil && *input.Password != "" {
		merged.Password = *input.Password
	} else if current.hasPassword {
		if !canReuseExistingSMTPPassword(current, host, port, username, merged.UseTLS) {
			return &InputError{Status: 400, Message: "修改服务器地址、端口、认证用户名或关闭 TLS 测试时，请重新输入 SMTP 密码"}
		}
		decrypted, err := m.decryptStoredPassword(current)
		if err != nil {
			log.Printf("[smtp] 测试发信读取持久化密码失败: %v", err)
			return &InputError{Status: 400, Message: "无法读取已保存的 SMTP 密码，请重新输入密码后测试"}
		}
		merged.Password = decrypted
	} else {
		merged.Password = ""
	}

	testCtx, cancel := context.WithTimeout(ctx, defaultSMTPTimeout)
	defer cancel()
	if err := m.deliverer.Deliver(
		testCtx,
		merged,
		to,
		"TransCraft SMTP 测试邮件",
		"这是一封来自 TransCraft 管理后台的 SMTP 配置测试邮件，收到此邮件说明发信配置已生效。",
	); err != nil {
		scrubbed := scrubSMTPAuth(err.Error(), merged.Username, merged.Password)
		log.Printf("[smtp] 发送测试邮件失败 host=%s port=%d: %s", host, port, scrubbed)
		var stageErr *smtpStageError
		if errors.As(err, &stageErr) && stageErr.publicMsg != "" {
			return &InputError{Status: 400, Message: "测试邮件发送失败: " + stageErr.publicMsg}
		}
		return &InputError{Status: 400, Message: "测试邮件发送失败，请检查服务器参数、TLS 模式及凭据"}
	}
	return nil
}

type smtpDeliverer struct{}

func smtpDialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return &smtpStageError{publicMsg: "目标 SMTP 地址解析失败", err: err}
	}
	ip := net.ParseIP(host)
	if isRestrictedSMTPIP(ip) {
		return &smtpStageError{publicMsg: "目标 SMTP 地址属于受限网络地址，已拒绝连接", err: fmt.Errorf("拒绝连接受限地址: %s", host)}
	}
	return nil
}

func (d *smtpDeliverer) Deliver(ctx context.Context, cfg config.SMTP, to, subject, textBody string) error {
	host, err := normalizeAndValidateHost(cfg.Host)
	if err != nil {
		return &smtpStageError{publicMsg: "SMTP 服务器地址无效或受限", err: err}
	}
	if host == "" {
		return &smtpStageError{publicMsg: "SMTP 服务器地址不能为空", err: errors.New("empty host")}
	}
	port := normalizeSMTPPort(cfg.Port)
	username := strings.TrimSpace(cfg.Username)
	fromRaw := strings.TrimSpace(cfg.From)
	if fromRaw == "" {
		fromRaw = username
	}
	toRaw := strings.TrimSpace(to)

	if containsControlChars(username) || containsControlChars(subject) || containsControlChars(toRaw) || containsControlChars(fromRaw) {
		return &smtpStageError{publicMsg: "邮件头字段包含非法控制字符", err: errors.New("header control char detected")}
	}
	fromAddr, err := mail.ParseAddress(fromRaw)
	if err != nil || !strings.Contains(fromAddr.Address, "@") || containsControlChars(fromAddr.Name) || containsControlChars(fromAddr.Address) {
		return &smtpStageError{publicMsg: "发件人地址格式无效", err: fmt.Errorf("发件人地址无效: %q", fromRaw)}
	}
	toAddr, err := mail.ParseAddress(toRaw)
	if err != nil || !strings.Contains(toAddr.Address, "@") || containsControlChars(toAddr.Address) {
		return &smtpStageError{publicMsg: "收件人地址格式无效", err: fmt.Errorf("收件人地址无效: %q", toRaw)}
	}

	normalizedBody := strings.ReplaceAll(strings.ReplaceAll(textBody, "\r\n", "\n"), "\r", "\n")
	normalizedBody = strings.ReplaceAll(normalizedBody, "\n", "\r\n")
	msg := strings.Join([]string{
		"From: " + fromAddr.String(),
		"To: " + toAddr.Address,
		"Date: " + time.Now().UTC().Format(time.RFC1123Z),
		"Subject: " + mime.BEncoding.Encode("UTF-8", subject),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"Content-Transfer-Encoding: 8bit",
		"",
		normalizedBody,
	}, "\r\n")

	deadline := time.Now().Add(defaultSMTPTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	deliverCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{
		Timeout: 15 * time.Second,
		Control: smtpDialControl,
	}
	var conn net.Conn
	if cfg.UseTLS && port == 465 {
		tlsDialer := &tls.Dialer{
			NetDialer: dialer,
			Config: &tls.Config{
				ServerName: host,
				MinVersion: tls.VersionTLS12,
			},
		}
		conn, err = tlsDialer.DialContext(deliverCtx, "tcp", addr)
		if err != nil {
			var stageErr *smtpStageError
			if errors.As(err, &stageErr) {
				return err
			}
			return &smtpStageError{publicMsg: "连接 SMTP 服务器或 TLS 握手失败", err: err}
		}
	} else {
		conn, err = dialer.DialContext(deliverCtx, "tcp", addr)
		if err != nil {
			var stageErr *smtpStageError
			if errors.As(err, &stageErr) {
				return err
			}
			return &smtpStageError{publicMsg: "连接 SMTP 服务器失败，请检查地址与端口", err: err}
		}
	}

	stopCancelWatch := context.AfterFunc(deliverCtx, func() {
		_ = conn.Close()
	})
	defer stopCancelWatch()

	if err := conn.SetDeadline(deadline); err != nil {
		_ = conn.Close()
		return &smtpStageError{publicMsg: "初始化 SMTP 连接超时失败", err: err}
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return &smtpStageError{publicMsg: "目标端口未返回有效的 SMTP 服务响应", err: err}
	}
	defer client.Close()

	if cfg.UseTLS && port != 465 {
		supported, _ := client.Extension("STARTTLS")
		if !supported {
			return &smtpStageError{publicMsg: "SMTP 服务器不支持 STARTTLS 加密", err: errors.New("STARTTLS unsupported")}
		}
		if err := client.StartTLS(&tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
		}); err != nil {
			return &smtpStageError{publicMsg: "开启 STARTTLS 加密失败，请检查证书或端口设置", err: err}
		}
	}

	if username != "" {
		authMech := chooseSMTPAuth(client, username, cfg.Password, host)
		if err := client.Auth(authMech); err != nil {
			return &smtpStageError{publicMsg: "SMTP 身份认证失败，请检查用户名和密码", err: err}
		}
	}

	if err := client.Mail(fromAddr.Address); err != nil {
		return &smtpStageError{publicMsg: "SMTP 服务器拒绝发件人地址", err: err}
	}
	if err := client.Rcpt(toAddr.Address); err != nil {
		return &smtpStageError{publicMsg: "SMTP 服务器拒绝收件人地址", err: err}
	}
	writer, err := client.Data()
	if err != nil {
		return &smtpStageError{publicMsg: "SMTP 服务器拒绝接收邮件内容", err: err}
	}
	if _, err := writer.Write([]byte(msg)); err != nil {
		return &smtpStageError{publicMsg: "写入邮件正文失败", err: err}
	}
	if err := writer.Close(); err != nil {
		return &smtpStageError{publicMsg: "提交邮件正文失败", err: err}
	}
	if err := client.Quit(); err != nil {
		log.Printf("[smtp] 邮件已入队但发送 QUIT 命令异常: %v", err)
	}
	return nil
}

func chooseSMTPAuth(client *smtp.Client, username, password, host string) smtp.Auth {
	if _, mechList := client.Extension("AUTH"); mechList != "" {
		tokens := strings.Fields(strings.ToUpper(mechList))
		hasPlain := false
		hasLogin := false
		for _, t := range tokens {
			if t == "PLAIN" {
				hasPlain = true
			} else if t == "LOGIN" {
				hasLogin = true
			}
		}
		if !hasPlain && hasLogin {
			return &smtpLoginAuth{username: username, password: password, host: host}
		}
	}
	return smtp.PlainAuth("", username, password, host)
}

type smtpLoginAuth struct {
	username string
	password string
	host     string
}

func isLocalSMTPHost(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1"
}

func (a *smtpLoginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && !isLocalSMTPHost(a.host) {
		return "", nil, errors.New("未加密连接禁止使用 LOGIN 明文认证")
	}
	if server.Name != a.host {
		return "", nil, errors.New("SMTP 主机名不匹配")
	}
	return "LOGIN", nil, nil
}

func (a *smtpLoginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	if strings.Contains(prompt, "user") {
		return []byte(a.username), nil
	}
	if strings.Contains(prompt, "pass") {
		return []byte(a.password), nil
	}
	return nil, fmt.Errorf("未知的 SMTP LOGIN 质询提示: %q", string(fromServer))
}
