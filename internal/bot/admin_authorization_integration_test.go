package bot

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"io"
	"net/http"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type telegramCapture struct {
	mu     sync.Mutex
	bodies []string
}

func (c *telegramCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.bodies = append(c.bodies, string(raw))
	c.mu.Unlock()
	result := `true`
	if strings.Contains(r.URL.Path, "sendMessage") || strings.Contains(r.URL.Path, "editMessage") {
		result = `{"message_id":1,"chat":{"id":77,"type":"private"},"text":"fixture"}`
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":` + result + `}`)), Request: r}, nil
}
func (c *telegramCapture) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.bodies, "\n")
}

func TestAdminCallbacksRegisterProcessUpdatePostgres(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	ctx := context.Background()
	user := uuid.MustParse("5db3bffc-50d2-4c1f-bd1c-8f638ea1da40")
	_, err := db.Exec("INSERT INTO users(id,email) VALUES($1,'fixture@example.test')", user)
	require.NoError(t, err)
	const ticket = "known-ticket"
	const secret = "PRIVATE-TICKET-CONTENT"
	require.NoError(t, repo.Ticket.Create(ctx, ticket, user))
	require.NoError(t, repo.Ticket.CreateMessage(ctx, &repository.TicketMessage{TicketID: ticket, SenderType: "user", SenderID: user.String(), Text: secret}))
	cfg := &config.Config{}
	require.NoError(t, repo.Settings.Set(ctx, "support_channel", "both"))
	svc := service.NewSupportService(cfg, repo, nil)
	for _, role := range []string{"non-admin", "deleted", "viewer", "admin", "moderator"} {
		t.Run(role, func(t *testing.T) {
			_, err := db.Exec("DELETE FROM admin_users")
			require.NoError(t, err)
			admin := &repository.AdminUser{Login: "fixture", PasswordHash: "unused", Role: role, Name: "Fixture", TelegramID: 77}
			if role != "non-admin" {
				require.NoError(t, repo.AdminUser.Create(ctx, admin))
			}
			if role == "deleted" {
				require.NoError(t, repo.AdminUser.Delete(ctx, admin.ID))
			}
			allowed := role == "admin" || role == "moderator"
			capture := &telegramCapture{}
			b, err := tele.NewBot(tele.Settings{Token: "123:fixture", Offline: true, Synchronous: true, Client: &http.Client{Transport: capture}, OnError: func(err error, _ tele.Context) { t.Errorf("dispatch error: %v", err) }})
			require.NoError(t, err)
			h := NewHandler(cfg, repo, &service.Services{Support: svc}, nil, &state.Manager{}, b, nil)
			h.Register()
			for _, endpoint := range []string{"admin_tickets_list", "admin_ticket_view", "admin_ticket_reply", "admin_ticket_close"} {
				t.Run(endpoint, func(t *testing.T) {
					require.NoError(t, repo.Ticket.UpdateStatus(ctx, ticket, "open"))
					before, err := repo.Ticket.GetByID(ctx, ticket)
					require.NoError(t, err)
					data := ticket
					if endpoint == "admin_tickets_list" {
						data = "1"
					}
					b.ProcessUpdate(tele.Update{ID: 1, Callback: &tele.Callback{ID: "fixture", Sender: &tele.User{ID: 77}, Message: &tele.Message{ID: 1, Chat: &tele.Chat{ID: 77, Type: tele.ChatPrivate}}, Data: "\f" + endpoint + "|" + data}})
					after, err := repo.Ticket.GetByID(ctx, ticket)
					require.NoError(t, err)
					if !allowed {
						require.Equal(t, before, after, "denied callback must not mutate ticket")
						require.NotContains(t, capture.text(), secret)
					}
					if allowed && endpoint == "admin_ticket_view" {
						require.Contains(t, capture.text(), secret)
					}
					if allowed && endpoint == "admin_ticket_close" {
						require.Equal(t, "closed", after.Status)
					} else {
						require.Equal(t, "open", after.Status)
					}
					var count int
					require.NoError(t, db.QueryRow("SELECT count(*) FROM ticket_messages").Scan(&count))
					require.Equal(t, 1, count)
				})
			}
			// Deleted membership must invalidate even an already established server actor.
			if allowed {
				stale := actor.WithContext(ctx, actor.Principal{Kind: actor.Staff, Channel: actor.Telegram, ID: strconv.Itoa(admin.ID), Role: role})
				require.NoError(t, repo.AdminUser.Delete(ctx, admin.ID))
				require.ErrorIs(t, svc.CloseTicket(stale, ticket), actor.ErrForbidden)
				require.ErrorIs(t, svc.ReplyToTicket(stale, service.ReplyRequest{TicketID: ticket, Text: "stale", AdminID: admin.ID}), actor.ErrForbidden)
				// A subsequent dispatch cannot read history after membership deletion.
				capture.mu.Lock()
				capture.bodies = nil
				capture.mu.Unlock()
				b.ProcessUpdate(tele.Update{ID: 2, Callback: &tele.Callback{ID: "deleted", Sender: &tele.User{ID: 77}, Message: &tele.Message{ID: 1, Chat: &tele.Chat{ID: 77, Type: tele.ChatPrivate}}, Data: "\fadmin_ticket_view|" + ticket}})
				require.NotContains(t, capture.text(), secret)
			}
		})
	}
}
