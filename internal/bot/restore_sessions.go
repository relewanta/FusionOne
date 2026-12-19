package bot

import (
	"context"
	"database/sql"
	"errors"
	"time"

	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/service"
)

func (h *Handler) WithR1RestoreSessions(source service.RestoreLinkSource, links *service.AccountLinkService, now func() time.Time) (*Handler, error) {
	if h == nil || h.services == nil || source == nil || links == nil || now == nil {
		return nil, auth.ErrRestoreSession
	}
	bound, err := links.WithR1RestoreSessions(source, now)
	if err != nil {
		return nil, err
	}
	clone := *h
	services := *h.services
	services.AccountLink = bound
	clone.services = &services
	clone.r1Sessions = source
	clone.r1Now = now
	return &clone, nil
}
func (h *Handler) allowRestoreBot() (string, bool) {
	if h.r1Sessions == nil {
		return "", true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	p, err := h.r1Sessions.ReadSessionPolicy(ctx)
	return p.Epoch, err == nil && p.Available(h.r1Now()) == nil
}

// Installed before handlers are registered, so commands, callbacks and media
// cannot use restored Redis state while primary recovery is held/uncertain.
func (h *Handler) restoreIngress(next tele.HandlerFunc) tele.HandlerFunc {
	return func(c tele.Context) error {
		if _, ok := h.allowRestoreBot(); !ok {
			return c.Send("Сервис восстанавливается. Попробуйте позже.")
		}
		if c.Sender() != nil && h.repo != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			user, err := h.repo.User.GetByTelegramID(ctx, c.Sender().ID)
			denied := false
			if err == nil && user != nil {
				denied, err = h.repo.SecurityDenied(ctx, "user", user.ID.String())
			}
			cancel()
			if (err != nil && !errors.Is(err, sql.ErrNoRows)) || denied {
				return c.Send("Доступ требует проверки владельца.")
			}
		}
		return next(c)
	}
}
