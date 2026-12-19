package bot

import (
	"context"
	tele "gopkg.in/telebot.v3"
	"net/url"
	"remnawave-fusion/internal/repository"
	"time"
)

func (h *Handler) showConsent(c tele.Context, st repository.AppSettings) error {
	menu := &tele.ReplyMarkup{}
	rows := []tele.Row{}
	base, _ := url.Parse(h.cfg.UserDomain)
	if base == nil || base.Host == "" {
		base, _ = url.Parse(h.cfg.MiniAppURL)
	}
	for _, doc := range []struct{ name, link string }{{"Условия сервиса", st.TermsUrl}, {"Правила", st.RulesUrl}, {"Политика конфиденциальности", st.PrivacyUrl}} {
		if doc.link == "" {
			continue
		}
		u, e := url.Parse(doc.link)
		if e != nil {
			continue
		}
		if base != nil {
			u = base.ResolveReference(u)
		}
		if u.Host != "" && (u.Scheme == "https" || u.Scheme == "http") {
			rows = append(rows, menu.Row(menu.URL(doc.name, u.String())))
		}
	}
	text := "<b>Перед началом</b>\n\nОзнакомьтесь с условиями сервиса и политикой конфиденциальности. Подтвердите, что принимаете условия и ознакомились с политикой."
	if st.DocumentsReady() {
		rows = append(rows, menu.Row(menu.Data("Принимаю", "legal_accept", st.LegalVersion()[:32])), menu.Row(menu.Data("Не принимаю", "legal_decline")))
	} else {
		text = "<b>Документы пока не опубликованы</b>\n\nНачать пользоваться сервисом можно будет после публикации условий. Обратитесь в поддержку."
	}
	rows = append(rows, menu.Row(menu.Data("Связаться с поддержкой", "support_ticket")))
	menu.Inline(rows...)
	return c.Send(text, menu, tele.ModeHTML)
}
func (h *Handler) requireConsent(c tele.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u, err := h.repo.User.EnsureUserTelegram(ctx, c.Sender().ID, c.Sender().Username)
	if err != nil {
		return false, c.Send("Не удалось загрузить аккаунт. Попробуйте позже.")
	}
	st, err := repository.LoadSettings(ctx, h.repo.Settings, h.cfg)
	if err != nil {
		return false, c.Send("Условия временно недоступны. Попробуйте позже.")
	}
	accepted, err := h.repo.HasLegalAcceptance(ctx, u.ID, st.LegalVersion())
	if err != nil {
		return false, c.Send("Не удалось проверить условия. Попробуйте позже.")
	}
	if !accepted {
		return false, h.showConsent(c, st)
	}
	return true, nil
}
func (h *Handler) handleAcceptConsent(c tele.Context) error {
	_ = c.Respond()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := repository.LoadSettings(ctx, h.repo.Settings, h.cfg)
	if err != nil {
		return c.Send("Условия временно недоступны. Попробуйте позже.")
	}
	if c.Data() != st.LegalVersion()[:32] {
		_ = c.Send("Документы обновились. Ознакомьтесь с новой редакцией.")
		return h.showConsent(c, st)
	}
	u, err := h.repo.User.EnsureUserTelegram(ctx, c.Sender().ID, c.Sender().Username)
	if err != nil {
		return c.Send("Не удалось загрузить аккаунт.")
	}
	if h.state != nil && !h.state.IncrementRateLimit("consent:"+u.ID.String(), 10, time.Minute) {
		return c.Send("Слишком много подтверждений. Подождите минуту.")
	}
	if err := h.services.Onboarding.Accept(ctx, u.ID, st.LegalVersion(), "bot"); err != nil {
		return c.Send("Не удалось сохранить подтверждение. Попробуйте снова.")
	}
	_ = c.Edit(&tele.ReplyMarkup{})
	return h.handleProfile(c)
}
func (h *Handler) handleDeclineConsent(c tele.Context) error {
	_ = c.Respond()
	_ = c.Edit(&tele.ReplyMarkup{})
	return c.Send("Без принятия условий начать пользоваться сервисом нельзя. Если передумаете, нажмите /start. Документы и поддержка остаются доступны.")
}
