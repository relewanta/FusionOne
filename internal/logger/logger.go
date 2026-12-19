package logger

import (
	"log/slog"
	"os"
	"strings"
	"time"
)

// Init инициализирует глобальный логгер slog
func Init(level string, secrets ...string) {
	opts := &slog.HandlerOptions{Level: logLevel(level), ReplaceAttr: redactAttr(secrets)}
	handler := slog.NewJSONHandler(os.Stdout, opts)
	slog.SetDefault(slog.New(handler))
}

func logLevel(level string) slog.Level {
	var l slog.Level
	switch strings.ToUpper(level) {
	case "DEBUG":
		l = slog.LevelDebug
	case "WARN":
		l = slog.LevelWarn
	case "ERROR":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}

	return l
}

func InitRetained(level, dir string, secrets ...string) (*ManagedLogs, error) {
	s, err := OpenManagedLogs(dir, time.Now)
	if err != nil {
		return nil, err
	}
	if _, err = s.Prune(); err != nil {
		s.Close()
		return nil, err
	}
	slog.SetDefault(slog.New(s.Handler(logLevel(level), secrets...)))
	return s, nil
}
