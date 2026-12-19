package logger

import (
	"bytes"
	"errors"
	"github.com/stretchr/testify/require"
	"log/slog"
	"testing"
)

func TestTelegramURLAndStructuredSecretsAreRedacted(t *testing.T) {
	var output bytes.Buffer
	secret := "123456:private-bot-token"
	log := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{ReplaceAttr: redactAttr([]string{secret})}))
	log.Warn("request to https://api.telegram.org/bot"+secret+"/getMe failed", "error", errors.New("POST https://api.telegram.org/bot"+secret+"/getMe"), "password", "do-not-log", slog.Group("nested", "secret", secret))
	require.NotContains(t, output.String(), secret)
	require.NotContains(t, output.String(), "do-not-log")
	require.Contains(t, output.String(), "[REDACTED]")
	require.Contains(t, output.String(), "getMe")
}

func TestDatabaseDSNAndConnectionFieldsAreRedacted(t *testing.T) {
	var output bytes.Buffer
	dsn := "postgres://runtime-user:synthetic-db-secret@db:5432/fusion?sslmode=disable"
	log := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{ReplaceAttr: redactAttr(nil)}))
	log.Error("database initialization failed: "+dsn,
		"database_url", dsn,
		"dsn", dsn,
		"connection_string", dsn,
		"postgresql", "postgresql://runtime-user:another-synthetic-secret@db/fusion",
		"redis_error", "redis://:synthetic-redis-secret@redis:6379/0",
	)
	for _, secret := range []string{"synthetic-db-secret", "another-synthetic-secret", "runtime-user:synthetic-db-secret", "runtime-user:another-synthetic-secret", "synthetic-redis-secret"} {
		require.NotContains(t, output.String(), secret)
	}
	require.Contains(t, output.String(), "[REDACTED]")
}

func TestQueueLoggerCannotBypassSecretRedaction(t *testing.T) {
	var output bytes.Buffer
	secret := "123456:private-queue-bot-token"
	log := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug, ReplaceAttr: redactAttr([]string{secret})}))
	queue := NewQueueLogger(log)
	for name, write := range map[string]func(...any){"debug": queue.Debug, "info": queue.Info, "warn": queue.Warn, "error": queue.Error} {
		t.Run(name, func(t *testing.T) {
			output.Reset()
			write(errors.New("POST https://api.telegram.org/bot" + secret + "/sendMessage: timeout"))
			require.NotContains(t, output.String(), secret)
			require.Contains(t, output.String(), "[REDACTED]")
			require.Contains(t, output.String(), "sendMessage")
		})
	}
}

func TestPIIMinimizationAndNestedValues(t *testing.T) {
	var output bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{ReplaceAttr: redactAttr(nil)}))
	log.Error("OTP delivery failed for customer@example.test at 203.0.113.7 otp=123456", "email", "other@example.test", "ip", "2001:db8::1", "initData", "signed-assertion-fixture", "request_body", "secret-body-fixture", "error", errors.New("https://vpn.example.test/sub/secret-link-fixture"), "details", map[string]any{"nested": map[string]any{"OTP": "654321", "Email": "nested@example.test", "support_body": "private-support-fixture"}})
	for _, secret := range []string{"customer@example.test", "203.0.113.7", "123456", "other@example.test", "2001:db8::1", "signed-assertion-fixture", "secret-body-fixture", "secret-link-fixture", "654321", "nested@example.test", "private-support-fixture"} {
		require.NotContains(t, output.String(), secret)
	}
	require.Contains(t, output.String(), "OTP delivery failed")
}
