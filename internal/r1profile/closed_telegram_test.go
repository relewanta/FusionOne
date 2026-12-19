package r1profile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
)

const closedTelegramFixtureSecret = "closed-telegram-fixture-secret-32-chars"

type failedClosedTelegramSender struct{}

func (failedClosedTelegramSender) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, ErrStartup
}

func TestClosedTelegramSQLUncertainSendIsNotAcknowledged(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.auth.Config.BotToken = "123:fixture"
	f.auth.ClosedTest, _ = parseClosedTestPolicy(initPolicy)
	cfg := &ClosedTelegramConfig{Secret: closedTelegramFixtureSecret, Username: "fixture_bot"}
	transport, err := newClosedTelegram(t.Context(), f.f.DB, cfg, &f.auth, failedClosedTelegramSender{})
	require.NoError(t, err)
	defer transport.Close()
	transport.bot.Handle("/start", func(c tele.Context) error { return c.Send("authorized test reply") })
	r := httptest.NewRequest("POST", closedTelegramPath, strings.NewReader(`{"update_id":1,"message":{"message_id":1,"from":{"id":987654321},"chat":{"id":987654321,"type":"private"},"text":"/start"}}`))
	r.Header.Set("X-Telegram-Bot-Api-Secret-Token", cfg.Secret)
	w := httptest.NewRecorder()
	transport.ServeHTTP(w, r)
	require.Equal(t, 502, w.Code)
	require.Empty(t, w.Body.String(), "transport errors may include the bot token")
}

func TestClosedTelegramSenderAllowsOnlyParticipantMessages(t *testing.T) {
	p, err := parseClosedTestPolicy(initPolicy)
	require.NoError(t, err)
	wire := &assemblyTelegram{}
	alive := true
	sender := &closedTelegramSender{base: wire, policy: p, token: "123:fixture", alive: func(context.Context) bool { return alive }}
	for _, tc := range []struct{ path, body string }{
		{"sendMessage", `{"chat_id":"987654321","text":"fixture"}`},
		{"sendMessage", `{"chat_id":987654321,"text":"fixture"}`},
		{"sendMessage", `{"chat_id":987654322}`},
		{"sendMessage", `{"chat_id":-987654321}`},
		{"sendMessage", `{"chat_id":"@someone"}`},
		{"sendMessage", `{"chat_id":"987654321","text":"` + strings.Repeat("x", 17<<10) + `"}`},
		{"sendMessage", `{"chat_id":`},
		{"sendDocument", `{"chat_id":987654321}`},
		{"setWebhook", `{}`},
		{"getUpdates", `{}`},
	} {
		r := httptest.NewRequest("POST", "https://api.telegram.org/bot123:fixture/"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		res, err := sender.RoundTrip(r)
		allowed := tc.path == "sendMessage" && strings.Contains(tc.body, "fixture") && len(tc.body) < 1024
		if allowed {
			require.NoError(t, err)
			res.Body.Close()
			require.NotEmpty(t, wire.take())
		} else {
			require.ErrorIs(t, err, ErrStartup)
			require.Empty(t, wire.take())
		}
	}
	for _, target := range []string{"http://api.telegram.org/bot123:fixture/sendMessage", "https://foreign.example/bot123:fixture/sendMessage", "https://api.telegram.org/bot123:fixture/sendMessage?redirect=yes"} {
		r := httptest.NewRequest("POST", target, strings.NewReader(`{"chat_id":987654321}`))
		r.Header.Set("Content-Type", "application/json")
		_, err := sender.RoundTrip(r)
		require.ErrorIs(t, err, ErrStartup)
	}
	alive = false
	r := httptest.NewRequest("POST", "https://api.telegram.org/bot123:fixture/sendMessage", strings.NewReader(`{"chat_id":987654321}`))
	r.Header.Set("Content-Type", "application/json")
	_, err = sender.RoundTrip(r)
	require.ErrorIs(t, err, ErrStartup)
	require.Empty(t, wire.take())
}

func TestClosedTelegramSQLWebhookBoundariesLeaseAndLoss(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.auth.Config.BotToken = "123:fixture"
	f.auth.Config.MiniAppURL = "https://my.example.test/app/"
	var err error
	f.auth.ClosedTest, err = parseClosedTestPolicy(`{"allowed_telegram_ids":[94001],"owner_approval_ref":"owner_test"}`)
	require.NoError(t, err)
	cfg := &ClosedTelegramConfig{Secret: closedTelegramFixtureSecret, Username: "fixture_bot"}
	require.NotContains(t, fmt.Sprintf("%v %#v", cfg, cfg), cfg.Secret)
	wire := &assemblyTelegram{}
	transport, err := newClosedTelegram(t.Context(), f.f.DB, cfg, &f.auth, wire)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, transport.Close()) })
	_, err = newClosedTelegram(t.Context(), f.f.DB, cfg, &f.auth, wire)
	require.ErrorIs(t, err, ErrStartup, "second instance must not acquire the bot lease")
	f.cfg.Auth = &f.auth
	f.cfg.Business = businessFixturePolicy()
	f.cfg.Telegram = transport.bot
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	started.closedTelegram = transport
	f.startup = started
	request := func(method, secret, body string) int {
		r := httptest.NewRequest(method, closedTelegramPath, strings.NewReader(body))
		r.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
		w := httptest.NewRecorder()
		started.handler().ServeHTTP(w, r)
		return w.Code
	}
	update := func(id, chat int64, kind tele.ChatType, text string) string {
		raw, e := json.Marshal(tele.Update{ID: 1, Message: &tele.Message{ID: 1, Sender: &tele.User{ID: id}, Chat: &tele.Chat{ID: chat, Type: kind}, Text: text}})
		require.NoError(t, e)
		return string(raw)
	}
	valid := update(94001, 94001, tele.ChatPrivate, "/start")
	require.Equal(t, 403, request("POST", "", valid))
	require.Equal(t, 403, request("POST", "wrong-secret", valid))
	require.Equal(t, 404, request("GET", cfg.Secret, valid))
	for _, bad := range []string{"{", valid + valid, strings.Repeat("x", 17<<10)} {
		require.Equal(t, 400, request("POST", cfg.Secret, bad))
	}
	for _, denied := range []string{update(94002, 94002, tele.ChatPrivate, "/start"), update(94001, -1, tele.ChatGroup, "/start"), update(94001, 94002, tele.ChatPrivate, "/start"), update(94001, 94001, tele.ChatPrivate, "/pay"), `{"update_id":1,"callback_query":{"id":"foreign"}}`} {
		require.Equal(t, 200, request("POST", cfg.Secret, denied))
	}
	require.Empty(t, wire.take(), "denied traffic must not send any message")
	require.Equal(t, 200, request("POST", cfg.Secret, valid))
	require.Contains(t, wire.take(), "https://my.example.test/app/")
	var users int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM users WHERE telegram_id IN (94001,94002)`).Scan(&users))
	require.Zero(t, users, "/start cannot create accounts or legal acceptance")
	f.mini(t, 94001)
	require.Equal(t, 200, request("POST", cfg.Secret, update(94001, 94001, tele.ChatPrivate, "/orders")))
	require.Contains(t, wire.take(), "Заказов пока нет")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code := request("POST", cfg.Secret, valid)
			if code != 200 && code != 503 {
				t.Errorf("parallel receiver status=%d", code)
			}
		}()
	}
	wg.Wait()
	require.NotEmpty(t, wire.take())
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true`)
	require.NoError(t, err)
	require.Equal(t, 200, request("POST", cfg.Secret, valid))
	require.Contains(t, wire.take(), "восстанавливается")
	// Losing the dedicated physical SQL session closes both ingress and sending;
	// the stale instance never silently reacquires its lock on another connection.
	_, err = f.f.DB.Exec(`SELECT pg_terminate_backend($1)`, transport.backend)
	require.NoError(t, err)
	require.Equal(t, 503, request("POST", cfg.Secret, valid))
	_, err = transport.bot.Send(&tele.Chat{ID: 94001}, "must not send")
	require.Error(t, err)
	require.Empty(t, wire.take())
	require.NoError(t, transport.Close())
	next, err := newClosedTelegram(t.Context(), f.f.DB, cfg, &f.auth, wire)
	require.NoError(t, err)
	require.True(t, next.alive(t.Context()))
	require.NoError(t, next.Close())
}

func TestClosedTelegramSQLStartupRequiresClosedPolicyAndReleasesLease(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.auth.Config.BotToken = "123:fixture"
	f.auth.ClosedTest, _ = parseClosedTestPolicy(initPolicy)
	f.cfg.Auth = &f.auth
	f.cfg.Business = businessFixturePolicy()
	f.cfg.ClosedTelegram = &ClosedTelegramConfig{Secret: closedTelegramFixtureSecret, Username: "fixture_bot"}
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	_, err = NewStartup(t.Context(), f.cfg)
	require.ErrorIs(t, err, ErrStartup)
	require.NoError(t, started.close())
	started, err = NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	require.NoError(t, started.close())
	f.auth.ClosedTest = nil
	_, err = NewStartup(t.Context(), f.cfg)
	require.ErrorIs(t, err, ErrStartup)
}
