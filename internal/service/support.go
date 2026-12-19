package service

import (
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/config"
	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/storage"
	"time"
)

type SupportService struct {
	r1         supportdto.Store
	now        func() time.Time
	cfg        *config.Config
	repo       *repository.Repository
	storage    *storage.Manager
	supportBot *tele.Bot
	notifier   notifier.Notifier
}

func NewSupportService(cfg *config.Config, repo *repository.Repository, storage *storage.Manager, clock ...func() time.Time) *SupportService {
	now := time.Now
	if len(clock) > 0 && clock[0] != nil {
		now = clock[0]
	}
	return &SupportService{now: now, cfg: cfg, repo: repo, storage: storage}
}

func (s *SupportService) SetSupportBot(b *tele.Bot) { s.supportBot = b }

func (s *SupportService) SetNotifier(n notifier.Notifier) { s.notifier = n }
