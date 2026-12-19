package bot

import (
	"context"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"io"
	"net/http"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/testutil"
	"strings"
	"testing"
)

type consentContext struct {
	tele.Context
	user     *tele.User
	data     string
	messages []string
	markup   *tele.ReplyMarkup
}

func (c *consentContext) Sender() *tele.User     { return c.user }
func (c *consentContext) Data() string           { return c.data }
func (c *consentContext) Message() *tele.Message { return nil }
func (c *consentContext) Send(what interface{}, opts ...interface{}) error {
	c.messages = append(c.messages, what.(string))
	for _, o := range opts {
		if m, ok := o.(*tele.ReplyMarkup); ok {
			c.markup = m
		}
	}
	return nil
}
func (c *consentContext) Respond(...*tele.CallbackResponse) error { return nil }
func (c *consentContext) Edit(interface{}, ...interface{}) error  { return nil }

type consentTransport struct{}

func (consentTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`))}, nil
}
func TestBotConsentIsExplicitVersionedAndShared(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	ctx := context.Background()
	cfg := &config.Config{TrialDays: 3, MiniAppURL: "https://example.test/app", UserDomain: "https://example.test"}
	bot, err := tele.NewBot(tele.Settings{Token: "123:fixture", Offline: true, Client: &http.Client{Transport: consentTransport{}}})
	require.NoError(t, err)
	h := &Handler{cfg: cfg, repo: repo, bot: bot, services: &service.Services{Onboarding: service.NewOnboardingService(repo, cfg)}}
	c := &consentContext{user: &tele.User{ID: 100001, Username: "fixture"}}
	require.NoError(t, repo.Settings.SetMultiple(ctx, map[string]string{"terms_url": "/terms", "privacy_url": "/privacy", "legal_revision": "1", "trial_enabled": "true", "trial_days": "3", "trial_devices": "2"}))
	ok, err := h.requireConsent(c)
	require.NoError(t, err)
	require.False(t, ok)
	require.Contains(t, c.messages[len(c.messages)-1], "Перед началом")
	var callback string
	for _, row := range c.markup.InlineKeyboard {
		for _, b := range row {
			if b.Text == "Принимаю" {
				callback = b.Data
			}
			if b.Text == "Условия сервиса" {
				require.Equal(t, "https://example.test/terms", b.URL)
			}
		}
	}
	require.NotEmpty(t, callback)
	require.LessOrEqual(t, len(callback), 64)
	require.NoError(t, h.handleDeclineConsent(c))
	u, err := repo.User.GetByTelegramID(ctx, c.user.ID)
	require.NoError(t, err)
	history, err := repo.LegalHistory(ctx, u.ID)
	require.NoError(t, err)
	require.Empty(t, history)
	settings, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	c.data = settings.LegalVersion()[:32]
	require.NoError(t, h.handleAcceptConsent(c))
	history, err = repo.LegalHistory(ctx, u.ID)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, "bot", history[0].Source)
	require.Contains(t, c.messages[len(c.messages)-1], "Подключаем пробный доступ")
	require.NoError(t, h.handleAcceptConsent(c))
	history, err = repo.LegalHistory(ctx, u.ID)
	require.NoError(t, err)
	require.Len(t, history, 1)
	ok, err = h.requireConsent(c)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, repo.Settings.Set(ctx, "legal_revision", "2"))
	require.NoError(t, h.handleAcceptConsent(c))
	history, err = repo.LegalHistory(ctx, u.ID)
	require.NoError(t, err)
	require.Len(t, history, 1, "old Telegram buttons must not confirm revised documents")
	settings, err = repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	require.NoError(t, service.NewOnboardingService(repo, cfg).Accept(ctx, u.ID, settings.LegalVersion(), "web"))
	ok, err = h.requireConsent(c)
	require.NoError(t, err)
	require.True(t, ok, "web acceptance is valid in the bot")
}
