package bot

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/botui"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/container"
	appHTTP "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

// Keep the running bot under test without receiving or sending real updates.
type startupPoller struct{ started chan struct{} }

func (p startupPoller) Poll(_ *tele.Bot, _ chan tele.Update, stop chan struct{}) {
	close(p.started)
	<-stop
}

func TestBotServiceStartConfiguresDefaultMenu(t *testing.T) {
	for _, mode := range []string{"webhook", "long-polling"} {
		for _, menu := range []string{"success", "api-error", "not-configured"} {
			t.Run(mode+"/"+menu, func(t *testing.T) {
				var mu sync.Mutex
				var menuRequests []map[string]json.RawMessage
				api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.URL.Path == "/bot123:test-only/setChatMenuButton" {
						var payload map[string]json.RawMessage
						if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
							t.Error(err)
							w.WriteHeader(http.StatusBadRequest)
							return
						}
						mu.Lock()
						menuRequests = append(menuRequests, payload)
						mu.Unlock()
						if menu == "api-error" {
							_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: test menu failure"}`)
							return
						}
					}
					_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
				}))
				defer api.Close()
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				require.NoError(t, err)
				_, port, err := net.SplitHostPort(listener.Addr().String())
				require.NoError(t, err)
				require.NoError(t, listener.Close())

				db, sql, err := sqlmock.New()
				require.NoError(t, err)
				defer db.Close()
				cfg := &config.Config{Port: port, BotToken: "123:test-only", MiniAppURL: "https://account.example.test/app/"}
				if mode == "webhook" {
					cfg.WebhookDomain = "https://account.example.test"
				}
				if menu == "not-configured" {
					cfg.MiniAppURL = ""
				}
				poller := startupPoller{started: make(chan struct{})}
				bot, err := tele.NewBot(tele.Settings{Token: cfg.BotToken, Offline: true, URL: api.URL, Client: botui.Client(api.Client()), Poller: poller})
				require.NoError(t, err)
				app := &container.Container{Config: cfg, DB: db, Repo: repository.New(db), Services: &service.Services{}}
				svc := &BotService{app: app, teleBot: bot, httpServer: appHTTP.NewServer(app, bot, nil)}
				finished := make(chan struct{})
				go func() { defer close(finished); svc.Start() }()
				select {
				case <-poller.started:
				case <-time.After(5 * time.Second):
					t.Fatal("bot startup did not reach the update poller")
				}
				t.Cleanup(func() {
					svc.Stop()
					select {
					case <-finished:
					case <-time.After(5 * time.Second):
						t.Error("bot did not shut down")
					}
				})

				client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
				defer client.CloseIdleConnections()
				response, err := client.Get("http://127.0.0.1:" + port + "/healthz")
				require.NoError(t, err)
				defer response.Body.Close()
				require.Equal(t, http.StatusOK, response.StatusCode)
				require.NoError(t, sql.ExpectationsWereMet())
				mu.Lock()
				defer mu.Unlock()
				if menu == "not-configured" {
					require.Empty(t, menuRequests)
					return
				}
				require.Len(t, menuRequests, 1)
				require.NotContains(t, menuRequests[0], "chat_id", "a default menu must omit the chat instead of dereferencing a nil User")
				var button tele.MenuButton
				require.NoError(t, json.Unmarshal(menuRequests[0]["menu_button"], &button))
				require.Equal(t, tele.MenuButtonWebApp, button.Type)
				require.Equal(t, "Открыть", button.Text)
				require.Equal(t, cfg.MiniAppURL, button.WebApp.URL)
				_, err = url.ParseRequestURI(button.WebApp.URL)
				require.NoError(t, err)
			})
		}
	}
}
