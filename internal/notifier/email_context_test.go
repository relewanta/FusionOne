package notifier

import (
	"context"
	"net"
	"remnawave-fusion/internal/config"
	"testing"
	"time"
)

func TestSMTPOTPCancellationInterruptsGreeting(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, e := listener.Accept()
		if e == nil {
			accepted <- conn
		}
	}()
	address := listener.Addr().(*net.TCPAddr)
	sender := NewSMTPNotifier(&config.Config{SMTPHost: "127.0.0.1", SMTPPort: address.Port, SMTPFrom: "fixture@example.test"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- sender.SendOTP(ctx, "recipient@example.test", "123456") }()
	var conn net.Conn
	select {
	case conn = <-accepted:
		defer conn.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("SMTP connection not accepted")
	}
	cancel()
	select {
	case err = <-done:
		if err == nil {
			t.Fatal("cancelled greeting succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SMTP sender ignored cancellation")
	}
}
