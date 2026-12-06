// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package push

import (
	"bufio"
	"context"
	"net"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEmailPusher_SMTPAddress(t *testing.T) {
	pusher := &EmailPusher{}
	tests := []struct {
		input string
		host  string
		addr  string
	}{
		{"smtp.example.com", "smtp.example.com", "smtp.example.com:25"},
		{"smtp.example.com:587", "smtp.example.com", "smtp.example.com:587"},
		{"localhost:smtp", "localhost", "localhost:25"},
		{"127.0.0.1:2525", "127.0.0.1", "127.0.0.1:2525"},
		{"::1", "::1", "[::1]:25"},
		{"[::1]:587", "::1", "[::1]:587"},
		{":587", "", ""},
		{"smtp.example.com:", "", ""},
		{"smtp.example.com:65536", "", ""},
		{"smtp..example.com", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			host, addr, err := parseEmailSMTPAddress(context.Background(), tt.input)
			cfgErr := pusher.ValidateConfig(Config{URL: tt.input, Key: "sender@example.com", Secret: "password"})
			if tt.addr == "" {
				require.Error(t, err)
				require.Error(t, cfgErr)
				return
			}
			require.NoError(t, err)
			require.NoError(t, cfgErr)
			require.Equal(t, tt.host, host)
			require.Equal(t, tt.addr, addr)
		})
	}
}

func TestEmailPusher_ValidateAddresses(t *testing.T) {
	pusher := &EmailPusher{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg := Config{URL: "localhost:25", Key: "sender@example.com", Secret: "password"}
	_, err := pusher.Send(ctx, cfg, "recipient", nil, "", nil)
	require.ErrorContains(t, err, "SMTP recipient")

	cfg.Key = "sender"
	require.ErrorContains(t, pusher.ValidateConfig(cfg), "SMTP sender")
	_, err = pusher.Send(ctx, cfg, "recipient@example.com", nil, "", nil)
	require.ErrorContains(t, err, "SMTP sender")
}

func TestEmailPusher_SendAndValidate(t *testing.T) {
	pusher := &EmailPusher{}
	require.Error(t, pusher.ValidateConfig(Config{URL: "", Key: "sender@example.com", Secret: "p"}))
	require.Error(t, pusher.ValidateConfig(Config{URL: "127.0.0.1:25", Key: "", Secret: "p"}))
	require.Error(t, pusher.ValidateConfig(Config{URL: "127.0.0.1:25", Key: "sender@example.com", Secret: ""}))
	require.NoError(t, pusher.ValidateConfig(Config{URL: "127.0.0.1:25", Key: "sender@example.com", Secret: "p"}))

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = l.Close() }()

	received := make(chan string, 1)
	go func() {
		conn, acceptErr := l.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		w := bufio.NewWriter(conn)
		tp := textproto.NewReader(bufio.NewReader(conn))
		send := func(line string) {
			_, _ = w.WriteString(line + "\r\n")
			_ = w.Flush()
		}

		send("220 mock SMTP ready")
		_, _ = tp.ReadLine() // EHLO
		send("250-mock\r\n250 AUTH PLAIN")
		_, _ = tp.ReadLine() // AUTH
		send("235 OK")
		_, _ = tp.ReadLine() // MAIL FROM
		send("250 OK")
		_, _ = tp.ReadLine() // RCPT TO
		send("250 OK")
		_, _ = tp.ReadLine() // DATA
		send("354 Start mail input")

		var body strings.Builder
		for {
			line, readErr := tp.ReadLine()
			if readErr != nil || line == "." {
				break
			}
			body.WriteString(line + "\n")
		}
		received <- body.String()
		send("250 OK")
		_, _ = tp.ReadLine() // QUIT
		send("221 Bye")
	}()

	_, err = pusher.Send(context.Background(), Config{
		Channel: "email",
		URL:     l.Addr().String(),
		Key:     "sender@example.com",
		Secret:  "secret",
	}, "ops@example.com", map[string]any{
		"title":   "Daily status\r\nReport & summary",
		"content": "Disk free < 10% & decreasing\nReview storage",
	}, "", map[string]any{"from_name": "OpenFlare, Operations"})
	require.NoError(t, err)

	rawMsg := <-received
	message, err := netmail.ReadMessage(strings.NewReader(rawMsg))
	require.NoError(t, err)
	require.Equal(t, "Daily statusReport & summary", message.Header.Get("Subject"))
	from, err := netmail.ParseAddress(message.Header.Get("From"))
	require.NoError(t, err)
	require.Equal(t, "OpenFlare, Operations", from.Name)
	require.Equal(t, "sender@example.com", from.Address)
	require.Equal(t, "ops@example.com", message.Header.Get("To"))
	require.Contains(t, rawMsg, "Report &amp; summary")
	require.Contains(t, rawMsg, "Disk free &lt; 10% &amp; decreasing<br/>Review storage")
}
