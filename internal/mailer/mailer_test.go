package mailer

import (
	"bufio"
	"context"
	"io"
	"mime/quotedprintable"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/shridarpatil/whatomate/internal/config"
)

// smtpSink is a tiny SMTP server that keeps the DATA of each message.
func smtpSink(t *testing.T) (port int, got chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got = make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close() //nolint:errcheck
		r := bufio.NewReader(conn)
		say := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		say("220 sink")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
				say("250 sink")
			case strings.HasPrefix(cmd, "DATA"):
				say("354 go")
				var b strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if l == ".\r\n" {
						break
					}
					b.WriteString(l)
				}
				got <- b.String()
				say("250 ok")
			case strings.HasPrefix(cmd, "QUIT"):
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, got
}

func TestSMTPSendsTextAndHTML(t *testing.T) {
	port, got := smtpSink(t)
	m := NewSMTP(config.EmailConfig{Host: "127.0.0.1", Port: port, From: "no-reply@example.com", TLS: "none"}, "Test Chat")
	msg := VerificationCode("ar", "sara@example.com", "سارة", "123456", "Test Chat", 15)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.Send(ctx, msg); err != nil {
		t.Fatal(err)
	}
	var data string
	select {
	case data = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("no message received")
	}
	for _, want := range []string{"To: sara@example.com", `"Test Chat" <no-reply@example.com>`, "multipart/alternative", "text/plain", "text/html"} {
		if !strings.Contains(data, want) {
			t.Errorf("message lacks %q", want)
		}
	}
	body, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(data)))
	if !strings.Contains(string(body), "123456") || !strings.Contains(string(body), "رمز تأكيد") {
		t.Error("message body lacks the code or the Arabic text")
	}
}

func TestSMTPRefusesWhenNotConfigured(t *testing.T) {
	m := NewSMTP(config.EmailConfig{}, "x")
	if err := m.Send(context.Background(), Message{To: "a@example.com"}); err == nil {
		t.Fatal("expected an error without a server")
	}
}

func TestAlreadyRegisteredHasNoCodeAndLinks(t *testing.T) {
	msg := AlreadyRegistered("en", "a@example.com", "Ali", "https://app.example.com/login", "Test Chat")
	if !strings.Contains(msg.Text, "https://app.example.com/login") || !strings.Contains(msg.HTML, `href="https://app.example.com/login"`) {
		t.Error("sign-in link missing")
	}
	if strings.Contains(msg.Subject, "code") {
		t.Error("no code in this email")
	}
	if !strings.Contains(msg.Text, "Hi Ali,") {
		t.Error("greeting missing")
	}
	noLink := AlreadyRegistered("ar", "a@example.com", "", "", "Test Chat")
	if strings.Contains(noLink.HTML, "href=") {
		t.Error("no link expected when the app address isn't set")
	}
}
