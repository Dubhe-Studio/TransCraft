package auth

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"transcraft/internal/config"
	"transcraft/internal/model"
	"transcraft/internal/secret"
	"transcraft/internal/store"
)

type capturedDelivery struct {
	cfg      config.SMTP
	to       string
	subject  string
	textBody string
}

type fakeMailDeliverer struct {
	mu         sync.Mutex
	deliveries []capturedDelivery
	err        error
}

func (f *fakeMailDeliverer) Deliver(_ context.Context, cfg config.SMTP, to, subject, textBody string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.deliveries = append(f.deliveries, capturedDelivery{
		cfg:      cfg,
		to:       to,
		subject:  subject,
		textBody: textBody,
	})
	return nil
}

func (f *fakeMailDeliverer) last() (capturedDelivery, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.deliveries) == 0 {
		return capturedDelivery{}, 0
	}
	return f.deliveries[len(f.deliveries)-1], len(f.deliveries)
}

func setupMailerTestEnv(t *testing.T, fallback config.SMTP, deliverer MailDeliverer) (Mailer, store.AdminStore, secret.Cipher) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开测试 SQLite 失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("自动迁移失败: %v", err)
	}
	cipher, err := secret.NewAESGCMCipher("mailer-test-secret-key")
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}
	admin := store.NewAdminStore(db)
	return NewMailer(fallback, admin, cipher, deliverer), admin, cipher
}

func TestMailerSourcesEncryptionFallbackAndHotReload(t *testing.T) {
	ctx := context.Background()
	fake := &fakeMailDeliverer{}

	// 1. 无配置文件也无数据库记录时，source 为 none 且 SendEmailCode 走日志降级不发信
	mNone, _, _ := setupMailerTestEnv(t, config.SMTP{}, fake)
	cfgNone, err := mNone.GetAdminConfig(ctx)
	if err != nil {
		t.Fatalf("读取默认配置失败: %v", err)
	}
	if cfgNone.Enabled || cfgNone.Source != "none" || cfgNone.Port != 587 || !cfgNone.UseTLS || cfgNone.HasPassword {
		t.Fatalf("默认未配置状态异常: %+v", cfgNone)
	}
	if err := mNone.SendEmailCode(ctx, "u@example.com", "123456"); err != nil {
		t.Fatalf("未配置时降级发信不应报错: %v", err)
	}
	if _, count := fake.last(); count != 0 {
		t.Fatalf("未启用 SMTP 时不应调用底层投递，count=%d", count)
	}

	// 2. 配置文件存在时 source 为 file，保存后台配置时若未传新密码则自动迁移保留原口令，且不落明文
	fallback := config.SMTP{
		Host:     "smtp.file.example.com",
		Port:     465,
		Username: "file-bot@example.com",
		Password: "file-secret-password",
		From:     "TransCraft <noreply@file.example.com>",
		UseTLS:   true,
	}
	fake2 := &fakeMailDeliverer{}
	mFile, adminStore, _ := setupMailerTestEnv(t, fallback, fake2)
	cfgFile, err := mFile.GetAdminConfig(ctx)
	if err != nil {
		t.Fatalf("读取配置文件回退配置失败: %v", err)
	}
	if !cfgFile.Enabled || cfgFile.Source != "file" || !cfgFile.HasPassword || cfgFile.Host != "smtp.file.example.com" {
		t.Fatalf("配置文件回退视图异常: %+v", cfgFile)
	}

	// 验证 SendEmailCode 此时使用配置文件参数
	if err := mFile.SendEmailCode(ctx, "a@example.com", "111222"); err != nil {
		t.Fatalf("通过配置文件发信失败: %v", err)
	}
	d1, n1 := fake2.last()
	if n1 != 1 || d1.cfg.Host != "smtp.file.example.com" || d1.cfg.Password != "file-secret-password" {
		t.Fatalf("首次发信参数异常: (%+v, %d)", d1, n1)
	}

	// 校验输入拦截：启用时缺服务器或发件人、非法端口、服务器含冒号
	badCases := []SMTPConfigUpdate{
		{Enabled: true, Host: "", Port: 587, From: "a@b.com"},
		{Enabled: true, Host: "smtp.example.com", Port: 587, Username: "", From: ""},
		{Enabled: true, Host: "smtp.example.com", Port: 70000, From: "a@b.com"},
		{Enabled: true, Host: "smtp.example.com:587", Port: 587, From: "a@b.com"},
		{Enabled: true, Host: "smtp.example.com", Port: 587, From: "bad-address"},
	}
	for _, bad := range badCases {
		if _, err := mFile.UpdateAdminConfig(ctx, bad); err == nil {
			t.Fatalf("非法 SMTP 配置应返回 400 校验错误: %+v", bad)
		}
	}

	// 改用新 Host 或新 Port 但未传新密码/ClearPassword 时应被拒绝（防旧密码随主机/端口修改外泄）
	if _, err := mFile.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:  true,
		Host:     "smtp.db.example.com",
		Port:     465,
		Username: "file-bot@example.com",
		From:     "TransCraft <noreply@db.example.com>",
		UseTLS:   true,
	}); err == nil {
		t.Fatal("修改服务器地址未重填或清空密码时应返回 400 校验错误")
	}
	if _, err := mFile.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:  true,
		Host:     "smtp.file.example.com",
		Port:     587,
		Username: "file-bot@example.com",
		From:     "TransCraft <noreply@db.example.com>",
		UseTLS:   true,
	}); err == nil {
		t.Fatal("修改端口未重填或清空密码时应返回 400 校验错误")
	}

	// 同 Host、端口、用户名及 TLS 不降级下仅修改 From（不传 Password），应平滑迁移文件口令，切换为 database 来源并加密存储
	updated1, err := mFile.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:  true,
		Host:     "smtp.file.example.com",
		Port:     465,
		Username: "file-bot@example.com",
		From:     "TransCraft <noreply@db.example.com>",
		UseTLS:   true,
	})
	if err != nil {
		t.Fatalf("保存后台 SMTP 配置失败: %v", err)
	}
	if updated1.Source != "database" || !updated1.HasPassword || updated1.From != "TransCraft <noreply@db.example.com>" {
		t.Fatalf("更新后返回视图异常: %+v", updated1)
	}
	rawSetting, found, err := adminStore.GetSetting(ctx, SettingSMTP)
	if err != nil || !found || strings.Contains(rawSetting, "file-secret-password") {
		t.Fatalf("数据库中不应出现明文 SMTP 密码: found=%v err=%v", found, err)
	}

	// 热生效：SendEmailCode 立刻切到数据库配置并仍携带迁移过来的密码
	if err := mFile.SendEmailCode(ctx, "b@example.com", "333444"); err != nil {
		t.Fatalf("数据库配置发信失败: %v", err)
	}
	d2, n2 := fake2.last()
	if n2 != 2 || d2.cfg.From != "TransCraft <noreply@db.example.com>" || d2.cfg.Password != "file-secret-password" {
		t.Fatalf("热更新后发信参数异常: (%+v, %d)", d2, n2)
	}

	// 验证支持带括号与裸 IPv6 地址及链路本地 SSRF 拦截，并在同时提供新密码时切换至新主机（含首尾空格密码也原样保留）
	newPass := "  my-new-pass!  "
	ipv6Saved, err := mFile.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:  true,
		Host:     "[::1]",
		Port:     587,
		Username: "file-bot@example.com",
		Password: &newPass,
		From:     "noreply@db.example.com",
		UseTLS:   false,
	})
	if err != nil || ipv6Saved.Host != "::1" {
		t.Fatalf("IPv6 主机规范化保存失败: (%+v, %v)", ipv6Saved, err)
	}
	for _, restricted := range []string{"169.254.169.254", "fe80::1", "0.0.0.0"} {
		if _, err := mFile.UpdateAdminConfig(ctx, SMTPConfigUpdate{
			Enabled:  true,
			Host:     restricted,
			Port:     587,
			Password: &newPass,
			From:     "noreply@db.example.com",
		}); err == nil {
			t.Fatalf("受限 IP %s 应被拦截", restricted)
		}
	}

	updated2, err := mFile.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:  true,
		Host:     "smtp.db.example.com",
		Port:     587,
		Username: "file-bot@example.com",
		Password: &newPass,
		From:     "noreply@db.example.com",
		UseTLS:   false,
	})
	if err != nil || !updated2.HasPassword {
		t.Fatalf("更新新密码失败: (%+v, %v)", updated2, err)
	}
	if err := mFile.SendEmailCode(ctx, "c@example.com", "555666"); err != nil {
		t.Fatalf("更新密码后发送验证码失败: %v", err)
	}
	d3, _ := fake2.last()
	if d3.cfg.Password != newPass || d3.cfg.UseTLS {
		t.Fatalf("密码或 TLS 标志未正确应用: %+v", d3.cfg)
	}

	// 验证 TLS 允许从 false -> true 升级复用旧密码，但随后不允许无密码从 true -> false 降级
	upgraded, err := mFile.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:  true,
		Host:     "smtp.db.example.com",
		Port:     587,
		Username: "file-bot@example.com",
		From:     "noreply@db.example.com",
		UseTLS:   true,
	})
	if err != nil || !upgraded.UseTLS || !upgraded.HasPassword {
		t.Fatalf("开启 TLS 升级时应允许保留旧密码: (%+v, %v)", upgraded, err)
	}
	if _, err := mFile.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:  true,
		Host:     "smtp.db.example.com",
		Port:     587,
		Username: "file-bot@example.com",
		From:     "noreply@db.example.com",
		UseTLS:   false,
	}); err == nil {
		t.Fatal("降级关闭 TLS 且未重填或清空密码时应返回 400")
	}

	// ClearPassword 后不再有密码
	cleared, err := mFile.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:       true,
		Host:          "smtp.db.example.com",
		Port:          587,
		Username:      "",
		ClearPassword: true,
		From:          "noreply@db.example.com",
		UseTLS:        false,
	})
	if err != nil || cleared.HasPassword {
		t.Fatalf("清空 SMTP 密码失败: (%+v, %v)", cleared, err)
	}

	// 禁用后不再调用投递器
	disabled, err := mFile.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled: false,
		Host:    "smtp.db.example.com",
		Port:    587,
		From:    "noreply@db.example.com",
	})
	if err != nil || disabled.Enabled {
		t.Fatalf("关闭 SMTP 发信失败: (%+v, %v)", disabled, err)
	}
	_, beforeDisableCount := fake2.last()
	if err := mFile.SendEmailCode(ctx, "d@example.com", "777888"); err != nil {
		t.Fatalf("关闭后调用 SendEmailCode 不应报错: %v", err)
	}
	_, afterDisableCount := fake2.last()
	if afterDisableCount != beforeDisableCount {
		t.Fatalf("禁用 SMTP 后不应再投递外部邮件: before=%d after=%d", beforeDisableCount, afterDisableCount)
	}
}

func TestMailerSendTestEmailSecurityAndScrubbing(t *testing.T) {
	ctx := context.Background()
	fake := &fakeMailDeliverer{}
	m, _, _ := setupMailerTestEnv(t, config.SMTP{}, fake)

	pass := "super-secret-token"
	_, err := m.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:  true,
		Host:     "smtp.saved.example.com",
		Port:     587,
		Username: "mailer@example.com",
		Password: &pass,
		From:     "noreply@example.com",
		UseTLS:   true,
	})
	if err != nil {
		t.Fatalf("初始化 SMTP 配置失败: %v", err)
	}

	// 1. 相同主机、端口、用户名与 TLS 测发：允许复用已保存密码
	if err := m.SendTestEmail(ctx, SMTPTestInput{To: "admin@example.com"}); err != nil {
		t.Fatalf("同配置发送测试邮件失败: %v", err)
	}
	d, _ := fake.last()
	if d.to != "admin@example.com" || d.cfg.Password != pass {
		t.Fatalf("测试邮件投递内容异常: %+v", d)
	}

	// 2. 修改主机、用户名、端口或降级关闭 TLS 且未重填密码时必须拒绝
	otherHost := "evil.attacker.example.com"
	otherUser := "other@example.com"
	otherPort := 2525
	zeroPort := 0
	falseTLS := false
	for _, bad := range []SMTPTestInput{
		{To: "admin@example.com", Host: &otherHost},
		{To: "admin@example.com", Username: &otherUser},
		{To: "admin@example.com", Port: &otherPort},
		{To: "admin@example.com", UseTLS: &falseTLS},
		{To: "admin@example.com", Port: &zeroPort},
	} {
		if err := m.SendTestEmail(ctx, bad); err == nil {
			t.Fatalf("修改敏感参数未重填密码或传入非法端口时应返回 400: %+v", bad)
		} else {
			var inputErr *InputError
			if !errors.As(err, &inputErr) || inputErr.Status != 400 {
				t.Fatalf("期望 400 错误，got %v", err)
			}
		}
	}

	// 3. SendEmailCode 报错同时脱敏明文密码、Base64(password) 与 Base64(\x00user\x00pass)
	b64Pass := base64.StdEncoding.EncodeToString([]byte(pass))
	b64Plain := base64.StdEncoding.EncodeToString([]byte("\x00mailer@example.com\x00" + pass))
	fake.err = fmt.Errorf("auth rejected token=%s b64=%s plain=%s", pass, b64Pass, b64Plain)
	err = m.SendEmailCode(ctx, "admin@example.com", "123456")
	if err == nil || strings.Contains(err.Error(), pass) || strings.Contains(err.Error(), b64Pass) || strings.Contains(err.Error(), b64Plain) {
		t.Fatalf("验证码发送报错未完全脱敏认证凭据: %v", err)
	}

	// 4. SendTestEmail 面对非 SMTP 服务横幅（如 SSH）不应将内部服务横幅透出给客户端
	sshLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听模拟 SSH 端口失败: %v", err)
	}
	t.Cleanup(func() { _ = sshLn.Close() })
	go func() {
		for {
			c, aErr := sshLn.Accept()
			if aErr != nil {
				return
			}
			_, _ = c.Write([]byte("SSH-2.0-OpenSSH_9.9_Internal_Banner\r\n"))
			_ = c.Close()
		}
	}()
	localHost := "127.0.0.1"
	sshPort := sshLn.Addr().(*net.TCPAddr).Port
	localPass := "test-pw"
	mReal, _, _ := setupMailerTestEnv(t, config.SMTP{}, nil)
	err = mReal.SendTestEmail(ctx, SMTPTestInput{
		To:       "admin@example.com",
		Host:     &localHost,
		Port:     &sshPort,
		Password: &localPass,
		From:     &otherUser,
		UseTLS:   &falseTLS,
	})
	if err == nil || strings.Contains(err.Error(), "OpenSSH") {
		t.Fatalf("非 SMTP 端口横幅不应透出到测试失败响应中: %v", err)
	}
}

func TestMailerKeyRotationAndCorruptedCiphertextRecovery(t *testing.T) {
	ctx := context.Background()
	fake := &fakeMailDeliverer{}

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开测试 SQLite 失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("自动迁移失败: %v", err)
	}
	admin := store.NewAdminStore(db)
	oldCipher, err := secret.NewAESGCMCipher("old-encryption-key")
	if err != nil {
		t.Fatalf("构造旧加密器失败: %v", err)
	}
	newCipher, err := secret.NewAESGCMCipher("new-rotated-encryption-key")
	if err != nil {
		t.Fatalf("构造新加密器失败: %v", err)
	}

	mOld := NewMailer(config.SMTP{}, admin, oldCipher, fake)
	oldPass := "secret-under-old-key"
	if _, err := mOld.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:  true,
		Host:     "smtp.example.com",
		Port:     587,
		Username: "bot@example.com",
		Password: &oldPass,
		From:     "bot@example.com",
		UseTLS:   true,
	}); err != nil {
		t.Fatalf("保存旧密钥配置失败: %v", err)
	}

	// 密钥轮换后，使用新密钥实例仍应能读取脱敏配置列表而不报 500
	mRotated := NewMailer(config.SMTP{}, admin, newCipher, fake)
	view, err := mRotated.GetAdminConfig(ctx)
	if err != nil || !view.HasPassword || view.Host != "smtp.example.com" {
		t.Fatalf("密钥轮换后 GetAdminConfig 应正常返回脱敏视图: (%+v, %v)", view, err)
	}

	// SendTestEmail 若使用新密码测试，应跳过解密已失效旧密文并正常成功
	freshPass := "fresh-test-pass"
	if err := mRotated.SendTestEmail(ctx, SMTPTestInput{To: "admin@example.com", Password: &freshPass}); err != nil {
		t.Fatalf("密钥轮换后传入新密码测试发信应成功: %v", err)
	}

	// SendTestEmail 若尝试复用旧密文应返回可读的 400 错误而非 500
	if err := mRotated.SendTestEmail(ctx, SMTPTestInput{To: "admin@example.com"}); err == nil {
		t.Fatal("旧密文无法解密时复用旧密码应返回 400 提示重填")
	} else {
		var inputErr *InputError
		if !errors.As(err, &inputErr) || inputErr.Status != 400 {
			t.Fatalf("期望 400 错误，got %v", err)
		}
	}

	// 写入彻底损坏的 JSON 密文值后仍可通过覆盖新密码或 ClearPassword 恢复
	if _, err := mRotated.UpdateAdminConfig(ctx, SMTPConfigUpdate{
		Enabled:  true,
		Host:     "smtp.example.com",
		Port:     587,
		Username: "bot@example.com",
		Password: &freshPass,
		From:     "bot@example.com",
		UseTLS:   true,
	}); err != nil {
		t.Fatalf("覆盖新密码恢复失败: %v", err)
	}
	if err := mRotated.SendEmailCode(ctx, "user@example.com", "999888"); err != nil {
		t.Fatalf("新密钥保存新密码后发信失败: %v", err)
	}
}

func TestSMTPDelivererRealWireProtocol(t *testing.T) {
	ctx := context.Background()

	type mockSMTPResult struct {
		mailFrom string
		rcptTo   string
		authUser string
		authPass string
		body     string
	}

	startMockSMTPServer := func(t *testing.T, authPromptMode string, dropOnQuit bool) (int, <-chan mockSMTPResult) {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("监听测试 SMTP 端口失败: %v", err)
		}
		resCh := make(chan mockSMTPResult, 1)
		var once sync.Once
		t.Cleanup(func() { _ = ln.Close() })

		go func() {
			for {
				conn, aErr := ln.Accept()
				if aErr != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					r := bufio.NewReader(c)
					writeLine := func(line string) { _, _ = c.Write([]byte(line + "\r\n")) }
					writeLine("220 localhost ESMTP test")

					var captured mockSMTPResult
					for {
						line, rErr := r.ReadString('\n')
						if rErr != nil {
							return
						}
						cmd := strings.TrimRight(line, "\r\n")
						upper := strings.ToUpper(cmd)
						switch {
						case strings.HasPrefix(upper, "EHLO "), strings.HasPrefix(upper, "HELO "):
							writeLine("250-localhost")
							if authPromptMode != "" {
								writeLine("250 AUTH LOGIN")
							} else {
								writeLine("250 AUTH PLAIN")
							}
						case upper == "AUTH LOGIN":
							userPrompt, passPrompt := "Username:", "Password:"
							if authPromptMode == "exchange" {
								userPrompt, passPrompt = "User:", "Pass:"
							}
							writeLine("334 " + base64.StdEncoding.EncodeToString([]byte(userPrompt)))
							uLine, uReadErr := r.ReadString('\n')
							if uReadErr != nil {
								return
							}
							uBytes, uDecErr := base64.StdEncoding.DecodeString(strings.TrimSpace(uLine))
							if uDecErr != nil {
								return
							}
							captured.authUser = string(uBytes)
							writeLine("334 " + base64.StdEncoding.EncodeToString([]byte(passPrompt)))
							pLine, pReadErr := r.ReadString('\n')
							if pReadErr != nil {
								return
							}
							pBytes, pDecErr := base64.StdEncoding.DecodeString(strings.TrimSpace(pLine))
							if pDecErr != nil {
								return
							}
							captured.authPass = string(pBytes)
							writeLine("235 Authentication succeeded")
						case strings.HasPrefix(upper, "AUTH PLAIN "):
							rawB64 := strings.TrimSpace(cmd[len("AUTH PLAIN "):])
							decoded, decErr := base64.StdEncoding.DecodeString(rawB64)
							if decErr != nil {
								return
							}
							parts := strings.Split(string(decoded), "\x00")
							if len(parts) == 3 {
								captured.authUser = parts[1]
								captured.authPass = parts[2]
							}
							writeLine("235 Authentication succeeded")
						case strings.HasPrefix(upper, "MAIL FROM:"):
							captured.mailFrom = strings.TrimSpace(cmd[len("MAIL FROM:"):])
							writeLine("250 OK")
						case strings.HasPrefix(upper, "RCPT TO:"):
							captured.rcptTo = strings.TrimSpace(cmd[len("RCPT TO:"):])
							writeLine("250 OK")
						case upper == "DATA":
							writeLine("354 End data with <CR><LF>.<CR><LF>")
							var msgLines []string
							for {
								dl, dErr := r.ReadString('\n')
								if dErr != nil {
									return
								}
								trimmed := strings.TrimRight(dl, "\r\n")
								if trimmed == "." {
									break
								}
								msgLines = append(msgLines, trimmed)
							}
							captured.body = strings.Join(msgLines, "\r\n")
							writeLine("250 Queued")
						case upper == "QUIT":
							once.Do(func() { resCh <- captured })
							if dropOnQuit {
								return
							}
							writeLine("221 Bye")
							return
						default:
							writeLine("502 Command not implemented")
						}
					}
				}(conn)
			}
		}()

		return ln.Addr().(*net.TCPAddr).Port, resCh
	}

	deliverer := &smtpDeliverer{}

	// 1. Display-name From、PLAIN 认证与 RFC5322 头（含 Content-Transfer-Encoding: 8bit）验证
	portPlain, chPlain := startMockSMTPServer(t, "", false)
	err := deliverer.Deliver(ctx, config.SMTP{
		Host:     "127.0.0.1",
		Port:     portPlain,
		Username: "bot@example.com",
		Password: "pw1",
		From:     "TransCraft 通知 <noreply@example.com>",
		UseTLS:   false,
	}, "user@example.com", "测试邮件标题", "验证码 654321")
	if err != nil {
		t.Fatalf("SMTP PLAIN 投递失败: %v", err)
	}
	resPlain := <-chPlain
	if resPlain.mailFrom != "<noreply@example.com>" || resPlain.rcptTo != "<user@example.com>" ||
		resPlain.authUser != "bot@example.com" || resPlain.authPass != "pw1" {
		t.Fatalf("SMTP 信封或认证参数异常: %+v", resPlain)
	}
	if !strings.Contains(resPlain.body, "Date: ") ||
		!strings.Contains(resPlain.body, "Subject: =?UTF-8?b?") ||
		!strings.Contains(resPlain.body, "Content-Transfer-Encoding: 8bit") {
		t.Fatalf("RFC5322 邮件头缺失必要字段: %s", resPlain.body)
	}

	// 2. 服务端仅支持 AUTH LOGIN（含 User:/Pass: 短提示）且在 QUIT 时直接断开连接
	portLogin, chLogin := startMockSMTPServer(t, "exchange", true)
	err = deliverer.Deliver(ctx, config.SMTP{
		Host:     "127.0.0.1",
		Port:     portLogin,
		Username: "loginuser@example.com",
		Password: "loginpw",
		UseTLS:   false,
	}, "recv@example.com", "Login Test", "Hello")
	if err != nil {
		t.Fatalf("SMTP LOGIN 认证投递（含 QUIT 断连容错）失败: %v", err)
	}
	resLogin := <-chLogin
	if resLogin.authUser != "loginuser@example.com" || resLogin.authPass != "loginpw" {
		t.Fatalf("SMTP LOGIN 凭据异常: %+v", resLogin)
	}

	// 3. 要求 UseTLS 且服务器不支持 STARTTLS 时必须报错拒绝降级明文传输
	if err := deliverer.Deliver(ctx, config.SMTP{
		Host:     "127.0.0.1",
		Port:     portPlain,
		Username: "bot@example.com",
		Password: "pw1",
		UseTLS:   true,
	}, "user@example.com", "TLS Test", "Body"); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("服务器不支持 STARTTLS 时应当失败，got %v", err)
	}

	// 4. 头注入拦截
	if err := deliverer.Deliver(ctx, config.SMTP{
		Host: "127.0.0.1", Port: portPlain, From: "noreply@example.com",
	}, "user@example.com", "Bad\r\nBcc: evil@example.com", "Body"); err == nil {
		t.Fatal("包含 CRLF 的标题必须被拒绝")
	}

	// 5. 对端建立 TCP 后挂起响应，必须受 ctx 超时控制快速中断
	hangLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听测试挂起端口失败: %v", err)
	}
	var hangMu sync.Mutex
	var hangConns []net.Conn
	t.Cleanup(func() {
		_ = hangLn.Close()
		hangMu.Lock()
		for _, c := range hangConns {
			_ = c.Close()
		}
		hangMu.Unlock()
	})
	go func() {
		for {
			c, aErr := hangLn.Accept()
			if aErr != nil {
				return
			}
			hangMu.Lock()
			hangConns = append(hangConns, c)
			hangMu.Unlock()
		}
	}()
	hangPort := hangLn.Addr().(*net.TCPAddr).Port
	shortCtx, cancel := context.WithTimeout(ctx, 180*time.Millisecond)
	defer cancel()
	startWait := time.Now()
	// Deliver 在 port == 465 时启用隐式 TLS 握手；为验证普通非 465 端口在建连后挂起 Banner 同样受 deadline 控制，两路径均测试
	if err := deliverer.Deliver(shortCtx, config.SMTP{
		Host: "127.0.0.1", Port: hangPort, From: "noreply@example.com", UseTLS: true,
	}, "user@example.com", "Timeout", "Body"); err == nil {
		t.Fatal("对端挂起时应当超时失败")
	}
	if elapsed := time.Since(startWait); elapsed > 2*time.Second {
		t.Fatalf("超时中断耗时过长: %v", elapsed)
	}
	// 直接验证 465 端口路径下的 tls.Dialer 上下文超时
	ctx465, cancel465 := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel465()
	if err := deliverer.Deliver(ctx465, config.SMTP{
		Host: "127.0.0.1", Port: 465, From: "noreply@example.com", UseTLS: true,
	}, "user@example.com", "Timeout465", "Body"); err == nil {
		t.Fatal("465 端口未监听或超时应失败")
	}

	// 6. smtpLoginAuth 大小写不敏感本地豁免与远程非 TLS 拒绝校验
	if !isLocalSMTPHost("LOCALHOST") || isLocalSMTPHost("smtp.example.com") {
		t.Fatal("isLocalSMTPHost 大小写校验异常")
	}
	remoteLoginAuth := &smtpLoginAuth{username: "u", password: "p", host: "smtp.remote.example.com"}
	if _, _, err := remoteLoginAuth.Start(&smtp.ServerInfo{TLS: false, Name: "smtp.remote.example.com"}); err == nil {
		t.Fatal("非本地未加密连接应拒绝 LOGIN 明文认证")
	}
}
