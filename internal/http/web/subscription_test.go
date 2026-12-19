package web

import (
	"context"
	"database/sql"
	"encoding/base64"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"io"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"strings"
	"testing"
	"time"
)

type subscriptionUserRepo struct {
	repository.UserRepository
	user *repository.User
}

func (r *subscriptionUserRepo) GetByID(context.Context, uuid.UUID) (*repository.User, error) {
	return r.user, nil
}

type subscriptionRoundTrip func(*http.Request) (*http.Response, error)

func (f subscriptionRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestCombinedSubscriptionHTTPKeepsPanelFormatAndHeaders(t *testing.T) {
	for _, format := range []string{"json", "raw", "base64", "invalid-json", "json-telegram", "json-telegram-no-bot"} {
		t.Run(format, func(t *testing.T) {
			db, m, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			repo := repository.New(db)
			id := uuid.New()
			expiry := time.Now().Add(time.Hour)
			repo.User = &subscriptionUserRepo{user: &repository.User{ID: id, IsActive: true, ExpireAt: sql.NullTime{Time: expiry, Valid: true}, SubscriptionURL: "https://panel.example.test/sub/main"}}
			if strings.HasPrefix(format, "json-telegram") {
				repo.User.(*subscriptionUserRepo).user.TelegramID = sql.NullInt64{Int64: 123456789, Valid: true}
			}
			m.ExpectQuery("SELECT user_id FROM combined_subscriptions").WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(id))
			m.ExpectQuery("SELECT enabled,squad_ids FROM bypass_config").WillReturnRows(sqlmock.NewRows([]string{"enabled", "squad_ids"}).AddRow(false, []byte("[]")))
			raw := []byte("vless://test-key@node.example.test:443#Direct\n")
			upstreamBody := raw
			expectedType := "text/plain; charset=utf-8"
			if strings.HasPrefix(format, "json") {
				upstreamBody = []byte(`[{"remarks":"Прямой","outbounds":[{"protocol":"vless","settings":{"custom":"preserved"}}]}]`)
				expectedType = "application/json; charset=utf-8"
			}
			if format == "base64" {
				upstreamBody = []byte(base64.StdEncoding.EncodeToString(raw))
			}
			if format == "invalid-json" {
				upstreamBody = []byte(`[{"outbounds":`)
			}
			previous := http.DefaultTransport
			http.DefaultTransport = subscriptionRoundTrip(func(request *http.Request) (*http.Response, error) {
				assert.Equal(t, "Happ/3.4.0", request.UserAgent())
				assert.Equal(t, "application/json", request.Header.Get("Accept"))
				assert.Equal(t, "https://panel.example.test/sub/main", request.URL.String())
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain"}, "Profile-Title": {"base64:panel-brand"}, "Profile-Update-Interval": {"3"}, "Profile-Web-Page-Url": {"https://panel.example.test/sub/main"}, "Routing": {"panel-routing"}, "Set-Cookie": {"private=secret"}, "Cache-Control": {"public,max-age=9999"}, "Subscription-Userinfo": {"upload=1; download=2; total=3"}}, Body: io.NopCloser(strings.NewReader(string(upstreamBody)))}, nil
			})
			t.Cleanup(func() { http.DefaultTransport = previous })
			cfg := &config.Config{SubBaseURL: "https://panel.example.test/sub", UserDomain: "https://account.example.test"}
			svc := service.NewUnifiedSubscriptionService(repo, cfg)
			h := &Handler{cfg: cfg, services: &service.Services{Subscription: svc}}
			// A local bot object only; no Telegram API request is made.
			if format != "json-telegram-no-bot" {
				h.teleBot = &tele.Bot{Me: &tele.User{Username: "kalitka_network_bot"}}
			}
			req := httptest.NewRequest("GET", "/api/sub/"+strings.Repeat("a", 64), nil)
			req.SetPathValue("token", strings.Repeat("a", 64))
			req.Header.Set("User-Agent", "Happ/3.4.0")
			req.Header.Set("Accept", "application/json")
			rec := httptest.NewRecorder()
			h.HandleCombinedSubscription(rec, req)
			if format == "invalid-json" {
				require.Equal(t, 503, rec.Code)
				require.Equal(t, "60", rec.Header().Get("Retry-After"))
				require.NotContains(t, rec.Body.String(), "outbounds")
			} else {
				require.Equal(t, 200, rec.Code)
				require.Equal(t, expectedType, rec.Header().Get("Content-Type"))
				require.Equal(t, string(upstreamBody), rec.Body.String())
				require.Equal(t, "base64:panel-brand", rec.Header().Get("Profile-Title"))
				require.Equal(t, "3", rec.Header().Get("Profile-Update-Interval"))
				require.Equal(t, "panel-routing", rec.Header().Get("Routing"))
				require.Empty(t, rec.Header().Get("Set-Cookie"))
				require.NotContains(t, rec.Header().Get("Subscription-Userinfo"), "total=")
				page := "https://account.example.test/dashboard"
				if format == "json-telegram" {
					page = "https://t.me/kalitka_network_bot?startapp"
				}
				require.Equal(t, page, rec.Header().Get("Profile-Web-Page-Url"))
				require.NotContains(t, rec.Header().Get("Profile-Web-Page-Url"), "/sub/")
			}
			require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
			require.NoError(t, m.ExpectationsWereMet())
		})
	}
}
