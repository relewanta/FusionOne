package logger

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/hibiken/asynq"
)

// Asynq's default logger writes directly to stderr, outside the configured
// redactor. Route its provider/network errors through the same safe handler.
func NewQueueLogger(log *slog.Logger) asynq.Logger {
	if log == nil {
		log = slog.Default()
	}
	return queueLogger{log: log}
}

type queueLogger struct{ log *slog.Logger }

func (l queueLogger) Debug(args ...any) { l.log.Debug(fmt.Sprint(args...)) }
func (l queueLogger) Info(args ...any)  { l.log.Info(fmt.Sprint(args...)) }
func (l queueLogger) Warn(args ...any)  { l.log.Warn(fmt.Sprint(args...)) }
func (l queueLogger) Error(args ...any) { l.log.Error(fmt.Sprint(args...)) }
func (l queueLogger) Fatal(args ...any) {
	l.log.Error(fmt.Sprint(args...))
	os.Exit(1)
}
