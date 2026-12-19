package notifier

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

var ErrMarketingNotAllowed = errors.New("пользователь не подписан на предложения")

type DeferredNotificationError struct{ Until time.Time }

func (e *DeferredNotificationError) Error() string {
	return "уведомление отложено на время после тихих часов"
}

type Notifier interface {
	Send(ctx context.Context, userID uuid.UUID, text string) error
	SendMailing(ctx context.Context, userID uuid.UUID, text string, mediaType string, mediaFileID string, rawMarkup string) error
	SendWithMarkup(ctx context.Context, userID uuid.UUID, text string, markup *tele.ReplyMarkup) error
	SendOTP(ctx context.Context, email, code string) error
	SendToAdmin(tgID int64, text string, markup *tele.ReplyMarkup) error
}
