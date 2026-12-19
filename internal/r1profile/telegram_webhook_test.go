package r1profile

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/telebot.v3"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/state"
)

type telegramSetWebhookCapture struct {
	params map[string]any
}

func (c *telegramSetWebhookCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/setWebhook") {
		return nil, errors.New("unexpected telegram method")
	}
	if err := json.NewDecoder(r.Body).Decode(&c.params); err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)), Request: r}, nil
}

func TestTelegramWebhookRegistrationUsesThePublicHTTPSURLWithoutDroppingUpdates(t *testing.T) {
	wire := &telegramSetWebhookCapture{}
	bot, err := telebot.NewBot(telebot.Settings{Token: "123456:fixture-token", Offline: true, Client: &http.Client{Transport: wire}})
	require.NoError(t, err)
	webhook := &telegramWebhook{bot: bot, publicURL: "https://my.example.test/tg/webhook", host: "my.example.test", secret: "fixture-secret-value-which-is-long-enough", botID: 123456}
	require.NoError(t, webhook.Register())
	require.True(t, webhook.Registered())
	require.Equal(t, "https://my.example.test/tg/webhook", wire.params["url"])
	require.Equal(t, webhook.secret, wire.params["secret_token"])
	require.NotContains(t, wire.params, "drop_pending_updates")
}

func telegramWebhookFixtureConfig(t *testing.T) (*TelegramWebhookConfig, *config.Config) {
	t.Helper()
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	keys, err := auth.NewMFAKeyring("k1", map[string]string{"k1": key})
	require.NoError(t, err)
	cfg := &config.Config{BotToken: "123456:fixture-token", JWTAdminSecret: strings.Repeat("a", 40), JWTUserSecret: strings.Repeat("u", 40), MFAKeys: keys, MiniAppURL: "https://my.example.test/app/"}
	webhook, err := parseTelegramWebhookConfig("a-private-secret-which-is-long-enough-123", "@fusion_fixture_bot", "https://my.example.test", cfg)
	require.NoError(t, err)
	return webhook, cfg
}

func TestParseTelegramWebhookConfigRequiresIndependentSecretHTTPSAndBotIdentity(t *testing.T) {
	webhook, cfg := telegramWebhookFixtureConfig(t)
	require.Equal(t, "https://my.example.test/tg/webhook", webhook.PublicURL)
	require.Equal(t, "my.example.test", webhook.Host)
	require.EqualValues(t, 123456, webhook.BotID)
	require.NotContains(t, webhook.String()+webhook.GoString(), webhook.Secret)
	for _, tc := range []struct{ secret, username, domain string }{
		{"short", "fusion_fixture_bot", "https://my.example.test"},
		{cfg.BotToken, "fusion_fixture_bot", "https://my.example.test"},
		{strings.Repeat("a", 40), "fusion_fixture_bot", "http://my.example.test"},
		{"a-private-secret-which-is-long-enough-123", "not valid", "https://my.example.test"},
		{"a-private-secret-which-is-long-enough-123", "fusion_fixture_bot", "https://user@my.example.test"},
		{"a-private-secret-which-is-long-enough-123", "fusion_fixture_bot", "https://my.example.test/path"},
	} {
		_, err := parseTelegramWebhookConfig(tc.secret, tc.username, tc.domain, cfg)
		require.ErrorIs(t, err, ErrStartup)
	}
}

func TestTelegramWebhookRejectsWrongBoundaryAndMalformedPayloadBeforeStorage(t *testing.T) {
	webhook, _ := telegramWebhookFixtureConfig(t)
	target := &telegramWebhook{secret: webhook.Secret, host: webhook.Host}
	request := func(method, host, secret, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://"+host+telegramWebhookPath, strings.NewReader(body))
		if secret != "" {
			r.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
		}
		if method == http.MethodPost {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		target.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, http.StatusNotFound, request(http.MethodPost, "other.example.test", webhook.Secret, `{}`).Code)
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, webhook.Host, "wrong-secret", `{}`).Code)
	require.Equal(t, http.StatusNotFound, request(http.MethodGet, webhook.Host, webhook.Secret, `{}`).Code)
	require.Equal(t, http.StatusBadRequest, request(http.MethodPost, webhook.Host, webhook.Secret, `{}`).Code)
	require.Equal(t, http.StatusBadRequest, request(http.MethodPost, webhook.Host, webhook.Secret, `{"update_id":1} {}`).Code)
	require.Equal(t, http.StatusBadRequest, request(http.MethodPost, webhook.Host, webhook.Secret, `{"update_id":0}`).Code)
	require.Equal(t, http.StatusRequestEntityTooLarge, request(http.MethodPost, webhook.Host, webhook.Secret, `{"update_id":1,"large":"`+strings.Repeat("x", 65<<10)+`"}`).Code)
	require.Equal(t, http.StatusUnsupportedMediaType, func() int {
		r := httptest.NewRequest(http.MethodPost, "https://"+webhook.Host+telegramWebhookPath, strings.NewReader(`{"update_id":1}`))
		r.Header.Set("X-Telegram-Bot-Api-Secret-Token", webhook.Secret)
		w := httptest.NewRecorder()
		target.ServeHTTP(w, r)
		return w.Code
	}())
}

func TestTelegramWebhookRedisDeduplicatesUpdatesAndRequiresRuntimeLease(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	webhook, _ := telegramWebhookFixtureConfig(t)
	client := state.New(strings.TrimSpace(testRedisAddr(t))).Client()
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	bot, err := telebot.NewBot(telebot.Settings{Token: "123456:fixture-token", Offline: true, Synchronous: true})
	require.NoError(t, err)
	bot.Me = &telebot.User{ID: webhook.BotID, Username: "fusion_fixture_bot", IsBot: true}
	failures := &atomic.Uint64{}
	transport, err := newTelegramWebhook(t.Context(), f.f.DB, client, bot, failures, webhook)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, transport.Close()) })
	_, err = newTelegramWebhook(t.Context(), f.f.DB, client, bot, failures, webhook)
	require.ErrorIs(t, err, ErrStartup, "one R1 runtime may own the bot webhook lease")
	updateID := time.Now().UnixNano() & 0x7fffffff
	body := `{"update_id":` + strconv.FormatInt(updateID, 10) + `,"message":{"message_id":1,"from":{"id":987654321},"chat":{"id":987654321,"type":"private"},"text":"ordinary message"}}`
	request := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, webhook.PublicURL, strings.NewReader(body))
		r.Host = webhook.Host
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Telegram-Bot-Api-Secret-Token", webhook.Secret)
		w := httptest.NewRecorder()
		transport.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, http.StatusOK, request().Code)
	require.Equal(t, http.StatusOK, request().Code, "delivered update retry must be acknowledged without reprocessing")
	transport.leaseMu.Lock()
	transport.discardConnLocked()
	transport.leaseMu.Unlock()
	body = strings.ReplaceAll(body, strconv.FormatInt(updateID, 10), strconv.FormatInt(updateID+2, 10))
	require.Equal(t, http.StatusOK, request().Code, "a lost PostgreSQL session lock is reacquired after recovery")
	pending := "r1:telegram:update:" + strconv.FormatInt(webhook.BotID, 10) + ":" + strconv.FormatInt(updateID+1, 10) + ":processing"
	require.NoError(t, client.Set(context.Background(), pending, "1", time.Minute).Err())
	body = strings.ReplaceAll(body, strconv.FormatInt(updateID+2, 10), strconv.FormatInt(updateID+1, 10))
	require.Equal(t, http.StatusServiceUnavailable, request().Code, "concurrent in-flight delivery must be retried by Telegram")
}

func TestTelegramWebhookRestartRetriesInflightAndDoesNotRedispatchCompletedUpdate(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	webhook, _ := telegramWebhookFixtureConfig(t)
	client := state.New(strings.TrimSpace(testRedisAddr(t))).Client()
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	var dispatches atomic.Int64
	newBot := func() *telebot.Bot {
		bot, botErr := telebot.NewBot(telebot.Settings{Token: "123456:fixture-token", Offline: true, Synchronous: true})
		require.NoError(t, botErr)
		bot.Me = &telebot.User{ID: webhook.BotID, Username: "fusion_fixture_bot", IsBot: true}
		bot.Handle("/event", func(telebot.Context) error {
			dispatches.Add(1)
			return nil
		})
		return bot
	}
	failures := &atomic.Uint64{}
	first, err := newTelegramWebhook(t.Context(), f.f.DB, client, newBot(), failures, webhook)
	require.NoError(t, err)
	updateID := time.Now().UnixNano() & 0x7fffffff
	key := "r1:telegram:update:" + strconv.FormatInt(webhook.BotID, 10) + ":" + strconv.FormatInt(updateID, 10)
	// This Redis lease represents a process that died after persisting the
	// in-flight marker. Redis outlives the R1 process/container restart.
	require.NoError(t, client.Set(t.Context(), key+":processing", "1", 2*time.Minute).Err())
	require.NoError(t, first.Close())
	second, err := newTelegramWebhook(t.Context(), f.f.DB, client, newBot(), failures, webhook)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, second.Close()) })
	body := `{"update_id":` + strconv.FormatInt(updateID, 10) + `,"message":{"message_id":1,"from":{"id":987654321},"chat":{"id":987654321,"type":"private"},"text":"/event"}}`
	request := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, webhook.PublicURL, strings.NewReader(body))
		r.Host = webhook.Host
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Telegram-Bot-Api-Secret-Token", webhook.Secret)
		w := httptest.NewRecorder()
		second.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, http.StatusServiceUnavailable, request().Code, "restart does not ACK an event with an unresolved in-flight marker")
	require.Zero(t, dispatches.Load())
	require.NoError(t, client.PExpire(t.Context(), key+":processing", time.Millisecond).Err(), "expire the abandoned processing lease in the isolated Redis instance")
	time.Sleep(10 * time.Millisecond)
	require.Equal(t, http.StatusOK, request().Code, "the preserved Telegram retry is accepted after the crashed lease expires")
	require.EqualValues(t, 1, dispatches.Load())
	require.Equal(t, http.StatusOK, request().Code, "a completed retry is ACKed without redispatch")
	require.EqualValues(t, 1, dispatches.Load())
	require.Greater(t, client.TTL(t.Context(), key+":done").Val(), time.Duration(0))
}

func testRedisAddr(t *testing.T) string {
	t.Helper()
	addr := strings.TrimSpace(os.Getenv("INTEGRATION_REDIS_ADDR"))
	if addr == "" {
		t.Skip("requires owned isolated Redis")
	}
	return addr
}
