// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package push

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"net"
	"net/smtp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Rain-kl/OpenFlare/pkg/mail"
)

const defaultEmailSMTPTimeout = 30 * time.Second

func init() {
	Register("email", &EmailPusher{})
}

// EmailPusher 极简 SMTP 邮件推送实现 (静态、解耦)
type EmailPusher struct{}

// Send 发送邮件
func (p *EmailPusher) Send(ctx context.Context, cfg Config, target string, body map[string]any, _ string, ext map[string]any) (string, error) {
	if cfg.URL == "" || cfg.Key == "" || cfg.Secret == "" {
		return "", errors.New("email: SMTP configuration (url, key, secret) is incomplete")
	}
	if target == "" {
		return "", errors.New("email: target email address is required")
	}
	host, addr, err := parseEmailSMTPAddress(ctx, cfg.URL)
	if err != nil {
		return "", fmt.Errorf("email: %w", err)
	}
	from, err := mail.ParseMailbox(cfg.Key)
	if err != nil {
		return "", fmt.Errorf("email: SMTP sender: %w", err)
	}
	if _, err := mail.ParseMailbox(target); err != nil {
		return "", fmt.Errorf("email: SMTP recipient: %w", err)
	}

	title, content := buildEscapedEmailFields(body)

	from.Name = "System Notification"
	if fn, ok := ext["from_name"].(string); ok && fn != "" {
		from.Name = mail.SanitizeHeaderValue(fn)
	}

	subjectHeader := fmt.Sprintf("Subject: %s\r\n", mail.SanitizeHeaderValue(title))
	fromHeader := fmt.Sprintf("From: %s\r\n", from.String())
	toHeader := fmt.Sprintf("To: %s\r\n", mail.SanitizeHeaderValue(target))
	mimeHeader := "MIME-version: 1.0;\r\nContent-Type: text/html; charset=\"UTF-8\";\r\n\r\n"

	htmlBody := fmt.Sprintf(`<html><body><h2>%s</h2><div>%s</div></body></html>`, html.EscapeString(title), content)
	msg := []byte(fromHeader + toHeader + subjectHeader + mimeHeader + htmlBody + "\r\n")

	auth := smtp.PlainAuth("", cfg.Key, cfg.Secret, host)
	if err := sendSMTPWithContext(ctx, addr, host, auth, cfg.Key, []string{target}, msg); err != nil {
		return "", fmt.Errorf("email: send smtp mail failed: %w", err)
	}

	return "", nil
}

// parseEmailSMTPAddress preserves the host-only form and resolves explicit ports
// before constructing the SMTP dial address.
func parseEmailSMTPAddress(ctx context.Context, raw string) (host, addr string, err error) {
	host, service, err := net.SplitHostPort(raw)
	if err != nil {
		host, service = raw, "25"
	}
	port, err := net.DefaultResolver.LookupPort(ctx, "tcp", service)
	if err != nil {
		return "", "", errors.New("invalid SMTP port")
	}
	if err := mail.ValidateSMTPAddress(host, port); err != nil {
		return "", "", err
	}
	return host, net.JoinHostPort(host, strconv.Itoa(port)), nil
}

func buildEscapedEmailFields(body map[string]any) (title, escapedHTMLContent string) {
	title = defaultTitle
	if t, ok := body["title"].(string); ok && t != "" {
		title = t
	}

	if c, ok := body["content"].(string); ok && c != "" {
		return title, strings.ReplaceAll(html.EscapeString(c), "\n", "<br/>")
	}

	if len(body) > 0 {
		keys := make([]string, 0, len(body))
		for k := range body {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("<p><b>%s</b>: %s</p>", html.EscapeString(k), html.EscapeString(fmt.Sprint(body[k]))))
		}
		escapedHTMLContent = strings.Join(parts, "")
	}
	return title, escapedHTMLContent
}

func sendSMTPWithContext(ctx context.Context, addr, host string, auth smtp.Auth, from string, to []string, msg []byte) error {
	dialCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		dialCtx, cancel = context.WithTimeout(ctx, defaultEmailSMTPTimeout)
		defer cancel()
	}

	conn, err := (&net.Dialer{Timeout: defaultEmailSMTPTimeout}).DialContext(dialCtx, "tcp", addr)
	if err != nil {
		return err
	}
	if deadline, ok := dialCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-dialCtx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer func() { _ = client.Close() }()

	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}
	if auth != nil {
		if ok, _ := client.Extension("AUTH"); !ok {
			return errors.New("SMTP server does not support authentication")
		}
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	for _, rcpt := range to {
		if err := client.Rcpt(rcpt); err != nil {
			return err
		}
	}
	wc, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := wc.Write(msg); err != nil {
		_ = wc.Close()
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	return client.Quit()
}

// ValidateConfig 校验邮件 SMTP 配置
func (p *EmailPusher) ValidateConfig(cfg Config) error {
	if cfg.URL == "" {
		return errors.New("SMTP host:port is required")
	}
	if cfg.Key == "" {
		return errors.New("SMTP username is required")
	}
	if cfg.Secret == "" {
		return errors.New("SMTP password is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultEmailSMTPTimeout)
	defer cancel()
	if _, _, err := parseEmailSMTPAddress(ctx, cfg.URL); err != nil {
		return err
	}
	if _, err := mail.ParseMailbox(cfg.Key); err != nil {
		return fmt.Errorf("SMTP sender: %w", err)
	}
	return nil
}
