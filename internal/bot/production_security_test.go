package bot

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

type forbiddenTelegramTransport struct{ t *testing.T }

func (transport forbiddenTelegramTransport) RoundTrip(*http.Request) (*http.Response, error) {
	transport.t.Fatal("an unconfigured bot must not call Telegram")
	return nil, nil
}

func TestMissingBotTokenDisablesTelegramWebhook(t *testing.T) {
	app := &container.Container{
		Config: &config.Config{WebhookDomain: "https://account.example.test", Port: "0"},
		Repo:   &repository.Repository{}, Services: &service.Services{},
		HTTPClient: &http.Client{Transport: forbiddenTelegramTransport{t}},
	}
	bot := New(app)
	require.Nil(t, bot.GetTeleBot())
	require.Nil(t, bot.webhookPoller)
	require.NotNil(t, bot.httpServer)
}
