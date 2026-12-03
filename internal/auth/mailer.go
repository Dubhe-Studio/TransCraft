package auth

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"net/smtp"
	"strings"

	"transcraft/internal/config"
)

// CodeSender 定义注册邮箱验证码的发送契约。
type CodeSender interface {
	// SendEmailCode 向目标邮箱投递一次性注册验证码。
	SendEmailCode(ctx context.Context, email, code string) error
}

type smtpCodeSender struct {
	cfg config.SMTP
}

// NewCodeSender 构造验证码投递器；未配置 SMTP 主机时自动降级为开发模式日志输出。
func NewCodeSender(cfg config.SMTP) CodeSender {
	return &smtpCodeSender{cfg: cfg}
}

func (s *smtpCodeSender) SendEmailCode(_ context.Context, email, code string) error {
	if strings.TrimSpace(s.cfg.Host) == "" {
		log.Printf("[dev-email] 注册验证码已生成 email=%s code=%s（未配置 smtp.host）", email, code)
		return nil
	}

	from := strings.TrimSpace(s.cfg.From)
	if from == "" {
		from = strings.TrimSpace(s.cfg.Username)
	}
	if from == "" {
		return fmt.Errorf("已配置 smtp.host，但缺少 smtp.from 或 smtp.username")
	}

	addr := net.JoinHostPort(s.cfg.Host, fmt.Sprintf("%d", s.cfg.Port))
	body := strings.Join([]string{
		fmt.Sprintf("From: %s", from),
		fmt.Sprintf("To: %s", email),
		"Subject: TransCraft 邮箱注册验证码",
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"",
		fmt.Sprintf("您的 TransCraft 注册验证码为：%s（10 分钟内有效）。", code),
	}, "\r\n")

	var auth smtp.Auth
	if strings.TrimSpace(s.cfg.Username) != "" {
		auth = smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)
	}

	if s.cfg.UseTLS && s.cfg.Port == 465 {
		return sendMailImplicitTLS(addr, s.cfg.Host, auth, from, email, []byte(body))
	}
	return smtp.SendMail(addr, auth, from, []string{email}, []byte(body))
}

func sendMailImplicitTLS(addr, host string, auth smtp.Auth, from, to string, msg []byte) error {
	conn, err := tls.Dial("tcp", addr, &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		return fmt.Errorf("连接 SMTP TLS 服务失败: %w", err)
	}
	defer conn.Close()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("初始化 SMTP 客户端失败: %w", err)
	}
	defer client.Quit()

	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP 身份认证失败: %w", err)
		}
	}
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("设置发件人失败: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("设置收件人失败: %w", err)
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("写入邮件正文失败: %w", err)
	}
	if _, err := writer.Write(msg); err != nil {
		return fmt.Errorf("发送邮件正文失败: %w", err)
	}
	return writer.Close()
}
