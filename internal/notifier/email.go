package notifier

import (
	"context"
	"crypto/tls"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"remnawave-fusion/internal/config"
)

type SMTPNotifier struct {
	cfg *config.Config
}

func NewSMTPNotifier(cfg *config.Config) *SMTPNotifier {
	return &SMTPNotifier{cfg: cfg}
}

// splitFrom разбирает SMTP_FROM: `Название <noreply@example.com>` или просто `noreply@example.com`.
// Для команды MAIL FROM нужен только адрес, а в заголовок From можно положить и имя
// (кириллица кодируется по RFC 2047).
func splitFrom(raw string) (envelope, header string, err error) {
	addr, err := mail.ParseAddress(strings.TrimSpace(raw))
	if err != nil {
		return "", "", fmt.Errorf("invalid SMTP_FROM %q: %w", raw, err)
	}
	return addr.Address, addr.String(), nil
}

func (s *SMTPNotifier) SendEmail(to, subject, body string) error {
	return s.SendEmailContext(context.Background(), to, subject, body)
}

func (s *SMTPNotifier) SendEmailContext(ctx context.Context, to, subject, body string) error {
	// Finish before the HTTP server's 15-second write deadline, including
	// time to return an explicit failure instead of an ambiguous connection EOF.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if s.cfg.SMTPHost == "" {
		return fmt.Errorf("SMTP is not configured")
	}

	if strings.ContainsAny(to, "\r\n") {
		return fmt.Errorf("invalid recipient")
	}
	from := s.cfg.SMTPFrom
	if from == "" {
		from = s.cfg.SMTPUser
	}

	envelopeFrom, headerFrom, err := splitFrom(from)
	if err != nil {
		return err
	}

	auth := smtp.PlainAuth("", s.cfg.SMTPUser, s.cfg.SMTPPass, s.cfg.SMTPHost)
	addr := net.JoinHostPort(s.cfg.SMTPHost, strconv.Itoa(s.cfg.SMTPPort))

	headers := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n", headerFrom, to, mime.QEncoding.Encode("utf-8", subject))
	msg := []byte(headers + body)

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tlsConfig := &tls.Config{ServerName: s.cfg.SMTPHost, MinVersion: tls.VersionTLS12}
	raw, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	var conn net.Conn = raw
	if s.cfg.SMTPPort == 465 {
		secure := tls.Client(raw, tlsConfig)
		if err = secure.HandshakeContext(ctx); err != nil {
			raw.Close()
			return err
		}
		conn = secure
	}
	defer conn.Close()
	// Closing the owned connection interrupts SMTP greeting/STARTTLS/DATA on
	// cancellation; no goroutine or network call can outlive the request bound.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, s.cfg.SMTPHost)
	if err != nil {
		return err
	}
	defer client.Close()
	if s.cfg.SMTPPort != 465 {
		if err = client.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("SMTP STARTTLS required: %w", err)
		}
	}
	if s.cfg.SMTPUser != "" {
		if err = client.Auth(auth); err != nil {
			return err
		}
	}
	if err = client.Mail(envelopeFrom); err != nil {
		return err
	}
	if err = client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err = w.Write(msg); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	return client.Quit()

}

func (s *SMTPNotifier) SendOTP(ctx context.Context, email, code string) error {
	subject := "Код авторизации"
	body := fmt.Sprintf(`
		<div style="font-family: sans-serif; padding: 20px; color: #18181b;">
			<h2 style="margin-bottom: 16px;">Код для входа в Личный Кабинет</h2>
			<div style="font-size: 32px; font-weight: bold; letter-spacing: 6px; padding: 16px 24px; background: #f4f4f5; display: inline-block; border-radius: 12px; color: #06b6d4;">%s</div>
			<p style="color: #71717a; margin-top: 20px; font-size: 14px;">Код действителен в течение 10 минут. Если вы не запрашивали вход, просто проигнорируйте это письмо.</p>
		</div>
	`, code)
	return s.SendEmailContext(ctx, email, subject, body)
}
