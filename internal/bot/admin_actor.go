package bot

import (
	"context"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"strconv"
	"time"
)

type staffContext struct {
	tele.Context
	ctx   context.Context
	admin *repository.AdminUser
}

func (h *Handler) authorizedAdmin(c tele.Context) (context.Context, *repository.AdminUser, bool) {
	if cached, ok := c.(*staffContext); ok {
		return cached.ctx, cached.admin, true
	}
	ctx := context.Background()
	if c.Sender() == nil || c.Sender().ID <= 0 || h.repo == nil || h.repo.AdminUser == nil {
		return ctx, nil, false
	}
	admin, err := h.repo.AdminUser.GetByTelegramID(ctx, c.Sender().ID)
	if err != nil || admin == nil || admin.ID <= 0 {
		return ctx, nil, false
	}
	if h.r1Sessions != nil {
		bound, cancel := context.WithTimeout(ctx, 2*time.Second)
		denied, e := h.repo.AdminSecurityDenied(bound, admin.ID)
		cancel()
		if e != nil || denied {
			return ctx, nil, false
		}
	}
	p := actor.Principal{Kind: actor.Staff, Channel: actor.Telegram, ID: strconv.Itoa(admin.ID), Role: admin.Role}
	if p.Authorize(actor.Support, "") != nil {
		return ctx, nil, false
	}
	return actor.WithContext(ctx, p), admin, true
}

// Every registered admin entry point and its helpers use the same role policy.
func (h *Handler) staffOnly(next tele.HandlerFunc) tele.HandlerFunc {
	return func(c tele.Context) error {
		ctx, admin, ok := h.authorizedAdmin(c)
		if !ok {
			if c.Callback() != nil {
				return c.Respond(&tele.CallbackResponse{Text: "Доступ запрещен", ShowAlert: true})
			}
			return nil
		}
		return next(&staffContext{Context: c, ctx: ctx, admin: admin})
	}
}
