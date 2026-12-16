// Copyright 2025 linux.do
// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"mime"
	"net"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"testing"
)

func TestSendMailMock(t *testing.T) {
	t.Run("send", func(t *testing.T) {
		testSendMailMock(t, SendMail)
	})
	t.Run("with log", func(t *testing.T) {
		testSendMailMock(t, func(ctx context.Context, cfg Config, to, subject, body string) error {
			log, err := SendMailWithLog(ctx, cfg, to, subject, body)
			if err == nil && !strings.Contains(log, "Mail sent successfully!") {
				t.Errorf("missing successful delivery in log: %s", log)
			}
			return err
		})
	})
}

func testSendMailMock(t *testing.T, send func(context.Context, Config, string, string, string) error) {
	t.Helper()
	// Start a mock SMTP server
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start mock smtp server: %v", err)
	}
	defer func() { _ = l.Close() }()

	port := l.Addr().(*net.TCPAddr).Port

	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		writer := bufio.NewWriter(conn)
		reader := bufio.NewReader(conn)
		tp := textproto.NewReader(reader)

		// 220 Ready
		_, _ = writer.WriteString("220 mock.smtp.com SMTP Ready\r\n")
		_ = writer.Flush()

		// Read HELO/EHLO
		_, _ = tp.ReadLine()
		_, _ = writer.WriteString("250-mock.smtp.com\r\n250 AUTH PLAIN\r\n")
		_ = writer.Flush()

		// Read AUTH PLAIN
		_, _ = tp.ReadLine()
		_, _ = writer.WriteString("235 Authentication successful\r\n")
		_ = writer.Flush()

		// Read MAIL FROM
		_, _ = tp.ReadLine()
		_, _ = writer.WriteString("250 OK\r\n")
		_ = writer.Flush()

		// Read RCPT TO
		_, _ = tp.ReadLine()
		_, _ = writer.WriteString("250 OK\r\n")
		_ = writer.Flush()

		// Read DATA
		_, _ = tp.ReadLine()
		_, _ = writer.WriteString("354 Start mail input\r\n")
		_ = writer.Flush()

		// Read body lines until dot
		for {
			line, err := tp.ReadLine()
			if err != nil || line == "." {
				break
			}
		}
		_, _ = writer.WriteString("250 OK\r\n")
		_ = writer.Flush()

		// Read QUIT
		_, _ = tp.ReadLine()
		_, _ = writer.WriteString("221 Bye\r\n")
		_ = writer.Flush()
	}()

	cfg := Config{
		Host:     "127.0.0.1",
		Port:     port,
		Username: "test@example.com",
		Password: "password",
	}

	err = send(context.Background(), cfg, "recipient@example.com", "Test Subject", "<h1>Test Body</h1>")
	if err != nil {
		t.Errorf("failed to send mail: %v", err)
	}
}

func TestValidateSMTPAddress(t *testing.T) {
	tests := []struct {
		name  string
		host  string
		port  int
		valid bool
	}{
		{"DNS host", "smtp.example.com", 587, true},
		{"local host", "localhost", 25, true},
		{"IPv4", "127.0.0.1", 465, true},
		{"IPv6", "::1", 587, true},
		{"absolute DNS host", "smtp.example.com.", 587, true},
		{"missing host", "", 587, false},
		{"empty DNS label", "smtp..example.com", 587, false},
		{"host with spaces", "mail server", 587, false},
		{"host with port", "smtp.example.com:587", 587, false},
		{"zero port", "smtp.example.com", 0, false},
		{"out of range port", "smtp.example.com", 65536, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateSMTPAddress(tt.host, tt.port); (err == nil) != tt.valid {
				t.Errorf("ValidateSMTPAddress(%q, %d) returned %v; valid = %t", tt.host, tt.port, err, tt.valid)
			}
		})
	}
}

func TestParseMailbox(t *testing.T) {
	tests := []struct {
		address string
		valid   bool
	}{
		{"recipient@example.com", true},
		{"support+daily@example.com", true},
		{`"Support Desk"@example.com`, true},
		{"operator@localhost", true},
		{"", false},
		{"recipient", false},
		{"recipient@", false},
		{"recipient@ example.com", false},
		{"Recipient <recipient@example.com>", false},
		{"first@example.com, second@example.com", false},
		{"recipient@example.com\r\nBcc: injected@example.com", false},
		{"recipient@example.com\nBcc: injected@example.com", false},
		{"recipient@example.com\rBcc: injected@example.com", false},
		{"recipient@example.com\x00", false},
	}
	for _, tt := range tests {
		if _, err := ParseMailbox(tt.address); (err == nil) != tt.valid {
			t.Errorf("ParseMailbox(%q) returned %v; valid = %t", tt.address, err, tt.valid)
		}
	}
}

func TestSMTPTLSConfig(t *testing.T) {
	const host = "smtp.example.com"
	cfg := smtpTLSConfig(host)
	if cfg.ServerName != host || cfg.InsecureSkipVerify || cfg.RootCAs != nil || cfg.MinVersion < tls.VersionTLS12 {
		t.Fatal("SMTP TLS must verify the server name using the system trust store and TLS 1.2 or newer")
	}
}

func TestSendMailValidation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg := Config{Host: "localhost", Port: smtpSSLPort, Username: "sender@example.com", Password: "password"}
	const recipient = "recipient"
	if err := SendMailHTML(ctx, cfg, recipient, "Test Subject", "Test Body"); err == nil || !strings.Contains(err.Error(), "SMTP recipient") {
		t.Fatalf("expected recipient validation error, got %v", err)
	}
	log, err := SendMailWithLog(ctx, cfg, recipient, "Test Subject", "Test Body")
	if err == nil || !strings.Contains(err.Error(), "SMTP recipient") {
		t.Fatalf("expected recipient validation error with log, got %v", err)
	}
	if !strings.Contains(log, "[Error]") || strings.Contains(log, "Connecting to") {
		t.Fatalf("expected validation error before connecting, got %q", log)
	}
}

func TestSanitizeHeaderValue(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"plain", "System Notification", "System Notification"},
		{"crlf stripped", "Daily\r\nReport", "DailyReport"},
		{"cr stripped", "a\rb", "ab"},
		{"lf stripped", "a\nb", "ab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SanitizeHeaderValue(tt.input); got != tt.want {
				t.Errorf("SanitizeHeaderValue(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestHTMLMessagePreservesContentAndEncodesHeaders(t *testing.T) {
	const body = "<h1>通知</h1>\r\n.\r\nBcc: injected@example.com\r\n" + "<p>content</p>"
	message := buildHTMLMessage("sender@example.com\r\nBcc: injected@example.com", "recipient@example.com\r\nCc: injected@example.com", "通知\r\nBcc: injected@example.com", strings.Repeat(body, 10))
	parsed, err := netmail.ReadMessage(strings.NewReader(message))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Header.Get("Bcc") != "" || parsed.Header.Get("Cc") != "" {
		t.Fatal("injected header")
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil || subject != "通知Bcc: injected@example.com" {
		t.Fatalf("subject = %q, err = %v", subject, err)
	}
	decoded, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, parsed.Body))
	if err != nil || string(decoded) != strings.Repeat(body, 10) {
		t.Fatalf("body changed, err = %v", err)
	}
}
