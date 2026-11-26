// Package mail is the sole delivery entry point for invitations and password resets.
//
// When no transport is configured (mode=none), it does not pretend to send: callers use
// Configured() to decide whether to return `unsupported` + details.reason=email_not_configured
// to the outside world, rather than falsely claiming "email sent".
package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/config"
)

// Sender delivers one plain-text email. Implementations must distinguish "delivered" from "not configured".
type Sender interface {
	Configured() bool
	Send(ctx context.Context, to, subject, body string) error
}

// New builds a sender from config.
func New(cfg config.Mail) Sender {
	if cfg.Mode == config.MailModeSMTP && strings.TrimSpace(cfg.Host) != "" {
		return &SMTP{cfg: cfg, timeout: 10 * time.Second}
	}
	return None{}
}

// None means the instance has no mail transport configured.
type None struct{}

func (None) Configured() bool { return false }

func (None) Send(context.Context, string, string, string) error {
	return errors.New("mail transport is not configured")
}

// SMTP delivers over STARTTLS or plain SMTP.
type SMTP struct {
	cfg     config.Mail
	timeout time.Duration
}

func (s *SMTP) Configured() bool { return true }

func (s *SMTP) Send(ctx context.Context, to, subject, body string) error {
	if strings.TrimSpace(to) == "" {
		return errors.New("mail recipient is required")
	}
	address := net.JoinHostPort(s.cfg.Host, fmt.Sprintf("%d", s.cfg.Port))
	dialer := &net.Dialer{Timeout: s.timeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(s.timeout))
	}
	client, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp handshake: %w", err)
	}
	defer func() { _ = client.Close() }()

	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if s.cfg.Username != "" {
		auth := smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(s.cfg.From); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("smtp recipient: %w", err)
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	message := strings.Join([]string{
		"From: " + s.cfg.From,
		"To: " + to,
		"Subject: " + subject,
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"",
		body,
	}, "\r\n")
	if _, err := writer.Write([]byte(message)); err != nil {
		_ = writer.Close()
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("smtp close: %w", err)
	}
	return client.Quit()
}
