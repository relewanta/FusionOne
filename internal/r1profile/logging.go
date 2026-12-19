package r1profile

import (
	"io"
	"log"
	"log/slog"

	"remnawave-fusion/internal/logger"
)

// ConfigureCanonicalLogs is process startup wiring. Without an explicit LOG-01
// directory diagnostic collection is disabled, not sent to an unretained sink.
// Call its cleanup only after runtime workers have drained.
func ConfigureCanonicalLogs(c *StartupConfig) (func(), error) {
	if c == nil {
		return nil, ErrStartup
	}
	previous := slog.Default()
	writer, flags, prefix := log.Writer(), log.Flags(), log.Prefix()
	restore := func() {
		slog.SetDefault(previous)
		log.SetOutput(writer)
		log.SetFlags(flags)
		log.SetPrefix(prefix)
	}
	if c.Auth == nil || c.Auth.Config == nil || c.Auth.Config.LogDirectory == "" {
		slog.SetDefault(slog.New(slog.NewJSONHandler(io.Discard, nil)))
		return restore, nil
	}
	cfg := c.Auth.Config
	webhookSecret := ""
	if c.TelegramWebhook != nil {
		webhookSecret = c.TelegramWebhook.Secret
	}
	logs, err := logger.InitRetained(cfg.LogLevel, cfg.LogDirectory, c.DatabaseURL, cfg.DatabaseURL, cfg.JWTAdminSecret, cfg.JWTUserSecret, cfg.BotToken, webhookSecret, cfg.SupportBotToken, cfg.APIToken, cfg.PlategaSecret, c.checkoutEnv.secret, c.checkoutEnv.simulatorSecret, cfg.SMTPPass, cfg.WebhookSecret, cfg.AdminPassword, cfg.MetricsToken)
	if err != nil {
		return nil, ErrStartup
	}
	c.Auth.Logs = logs
	return func() { restore(); logs.Close() }, nil
}
