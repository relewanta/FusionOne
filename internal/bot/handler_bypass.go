package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"
)

func (h *Handler) handleBypassTraffic(c tele.Context) error {
	ok, err := h.requireConsent(c)
	if !ok {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u, err := h.repo.User.EnsureUserTelegram(ctx, c.Sender().ID, c.Sender().Username)
	if err != nil || h.services.Bypass == nil {
		return c.Send("Не удалось загрузить пакеты. Попробуйте позже.")
	}
	v, err := h.services.Bypass.View(ctx, u.ID)
	if err != nil {
		return c.Send("Не удалось загрузить расход трафика. Попробуйте позже.")
	}
	if !v.Enabled {
		return c.Send("Пакеты обходного трафика пока недоступны.")
	}
	text := fmt.Sprintf("🌐 Трафик для обхода\n\nОсталось: %.2f ГБ\nИспользовано: %.2f ГБ\n\nПакеты складываются. Обход работает при активном основном тарифе.\nСсылка подписки остаётся прежней.", float64(v.RemainingBytes)/1e9, float64(v.UsedBytes)/1e9)
	if v.Provisioning {
		text += "\n\nОплаченные изменения ещё активируются; повторная покупка не нужна."
	}
	menu := &tele.ReplyMarkup{}
	menu.Inline(menu.Row(menu.WebApp("Выбрать пакет", &tele.WebApp{URL: strings.TrimRight(h.cfg.MiniAppURL, "/") + "/billing?target=bypass"})))
	return c.Send(text, menu)
}
