package bot

import (
	tele "gopkg.in/telebot.v3"
	"time"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
)

type Handler struct {
	r1Sessions service.RestoreLinkSource
	r1Now      func() time.Time
	cfg        *config.Config
	repo       *repository.Repository
	services   *service.Services
	payManager *payment.Manager
	state      *state.Manager
	bot        *tele.Bot
	supportBot *tele.Bot
}

func NewHandler(cfg *config.Config, repo *repository.Repository, services *service.Services, payManager *payment.Manager, sm *state.Manager, bot *tele.Bot, supportBot *tele.Bot) *Handler {
	return &Handler{cfg: cfg, repo: repo, services: services, payManager: payManager, state: sm, bot: bot, supportBot: supportBot}
}

func (h *Handler) setState(tgID int64, state, data string) {
	if h.state != nil {
		_ = h.state.Set(tgID, state, data)
	}
}

func (h *Handler) clearState(tgID int64) {
	if h.state != nil {
		_ = h.state.Clear(tgID)
	}
}

func (h *Handler) markActive(tgID int64) {
	if h.state != nil && h.repo != nil {
		h.state.MarkActive(h.repo.DB(), tgID)
	}
}

func (h *Handler) getBotUsername() string {
	if h.bot != nil && h.bot.Me != nil {
		return h.bot.Me.Username
	}
	return ""
}

func (h *Handler) getSupportBotUsername() string {
	if h.supportBot != nil && h.supportBot.Me != nil {
		return h.supportBot.Me.Username
	}
	return ""
}
