package admin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func supportUser(t *testing.T, db *sql.DB) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := db.Exec("INSERT INTO users(id,email) VALUES($1,$2)", id, id.String()+"@example.test")
	require.NoError(t, err)
	return id
}
func supportMessage(t *testing.T, repo *repository.Repository, ticket, kind, sender, text string) *repository.TicketMessage {
	t.Helper()
	m := &repository.TicketMessage{TicketID: ticket, SenderType: kind, SenderID: sender, Text: text}
	require.NoError(t, repo.Ticket.CreateMessage(context.Background(), m))
	return m
}
func TestSupportExperienceSQLReadCursorsAndClosedHistory(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	user, other := supportUser(t, db), supportUser(t, db)
	require.NoError(t, repo.Ticket.Create(ctx, "old", user))
	first := supportMessage(t, repo, "old", "user", user.String(), "Не работает & <подключение>")
	reply := supportMessage(t, repo, "old", "admin", "1", "Откройте настройку")
	state, err := repo.UserSupportState(ctx, user)
	require.NoError(t, err)
	require.Equal(t, 1, state.UnreadCount)
	require.NoError(t, repo.Ticket.UpdateStatus(ctx, "old", "closed"))
	messages, more, err := repo.SupportMessagesPage(ctx, &user, "", 0)
	require.NoError(t, err)
	require.False(t, more)
	require.Len(t, messages, 2)
	require.Equal(t, first.Text, messages[0].Text)
	messages, _, err = repo.SupportMessagesPage(ctx, &other, "", 0)
	require.NoError(t, err)
	require.Empty(t, messages)
	require.NoError(t, repo.ReadUserSupport(ctx, other, reply.ID))
	state, err = repo.UserSupportState(ctx, user)
	require.NoError(t, err)
	require.Equal(t, 1, state.UnreadCount, "other users cannot mark someone else's reply read")
	require.NoError(t, repo.Ticket.Create(ctx, "new", user))
	second := supportMessage(t, repo, "new", "admin", "1", "Проверьте новый сервер")
	require.NoError(t, repo.ReadUserSupport(ctx, user, reply.ID))
	state, err = repo.UserSupportState(ctx, user)
	require.NoError(t, err)
	require.Equal(t, 1, state.UnreadCount, "a later reply stays unread")
	require.NoError(t, repo.ReadUserSupport(ctx, user, first.ID))
	state, err = repo.UserSupportState(ctx, user)
	require.NoError(t, err)
	require.Equal(t, 1, state.UnreadCount, "cursor cannot move backwards")
	require.NoError(t, repo.ReadUserSupport(ctx, user, second.ID))
	state, err = repo.UserSupportState(ctx, user)
	require.NoError(t, err)
	require.Zero(t, state.UnreadCount)
	require.NoError(t, repo.ReadAdminSupport(ctx, "old", 1, first.ID))
	rows, err := repo.SupportQueue(ctx, "closed", 1, "", false, 0)
	require.NoError(t, err)
	require.Zero(t, rows.Tickets[0].UnreadCount)
	rows, err = repo.SupportQueue(ctx, "closed", 2, "", false, 0)
	require.NoError(t, err)
	require.Equal(t, 1, rows.Tickets[0].UnreadCount, "operator cursors are independent")
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM support_notifications").Scan(&count))
	require.Equal(t, 2, count)
	require.Error(t, repo.Ticket.CreateMessage(ctx, &repository.TicketMessage{TicketID: "old", SenderType: "admin", SenderID: "1", Text: "late"}))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM support_notifications").Scan(&count))
	require.Equal(t, 2, count, "closed ticket cannot create a reply or a notification")
}
func TestSupportExperienceSQLStableRetryAndPagination(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	user := supportUser(t, db)
	cfg := &config.Config{}
	svc := service.NewSupportService(cfg, repo, nil)
	require.Error(t, svc.ProcessWebUserMessage(ctx, user, "", nil, "", ""))
	key := uuid.NewString()
	require.NoError(t, svc.ProcessWebUserMessage(ctx, user, "Оплата <не прошла> & чек", nil, "", "", key))
	require.NoError(t, svc.ProcessWebUserMessage(ctx, user, "Оплата <не прошла> & чек", nil, "", "", key))
	ticket, err := repo.Ticket.GetOpenByUserID(ctx, user)
	require.NoError(t, err)
	admin := &repository.AdminUser{Login: "actor-fixture", PasswordHash: "unused", Role: "admin", Name: "Fixture", TelegramID: 77}
	require.NoError(t, repo.AdminUser.Create(ctx, admin))
	ctx = actor.WithContext(ctx, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(admin.ID), Role: admin.Role})
	request := service.ReplyRequest{TicketID: ticket.ID, AdminID: 1, Text: "Посмотрите историю", RequestID: uuid.NewString()}
	require.NoError(t, svc.ReplyToTicket(ctx, request))
	require.NoError(t, repo.Ticket.UpdateStatus(ctx, ticket.ID, "closed"))
	require.NoError(t, svc.ReplyToTicket(ctx, request), "retry succeeds even if ticket was closed after commit")
	request.Text = "different"
	require.Error(t, svc.ReplyToTicket(ctx, request))
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM ticket_messages").Scan(&count))
	require.Equal(t, 2, count)
	require.NoError(t, repo.Ticket.Create(ctx, "long", user))
	for i := 0; i < 103; i++ {
		supportMessage(t, repo, "long", "user", user.String(), fmt.Sprint(i))
	}
	recent, more, err := repo.SupportMessagesPage(ctx, &user, "", 0)
	require.NoError(t, err)
	require.True(t, more)
	require.Len(t, recent, 100)
	previous, more, err := repo.SupportMessagesPage(ctx, &user, "", recent[0].ID)
	require.NoError(t, err)
	require.False(t, more)
	require.Len(t, previous, 5)
	require.Less(t, previous[len(previous)-1].ID, recent[0].ID)
	// Parallel retries share a message/outbox entry.
	concurrent := service.ReplyRequest{TicketID: "long", AdminID: 1, Text: "Один ответ", RequestID: uuid.NewString()}
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- svc.ReplyToTicket(ctx, concurrent) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM ticket_messages WHERE request_key=$1", concurrent.RequestID).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM support_notifications").Scan(&count))
	require.Equal(t, 2, count)
}

type supportTestNotifier struct {
	failure bool
	calls   int
	text    string
	markup  *tele.ReplyMarkup
}

func (n *supportTestNotifier) Send(_ context.Context, _ uuid.UUID, _ string) error { return nil }
func (n *supportTestNotifier) SendMailing(_ context.Context, _ uuid.UUID, _ string, _ string, _ string, _ string) error {
	return nil
}
func (n *supportTestNotifier) SendWithMarkup(_ context.Context, _ uuid.UUID, text string, markup *tele.ReplyMarkup) error {
	n.calls++
	n.text = text
	n.markup = markup
	if n.failure {
		return errors.New("offline")
	}
	return nil
}
func (n *supportTestNotifier) SendOTP(_ context.Context, _, _ string) error             { return nil }
func (n *supportTestNotifier) SendToAdmin(_ int64, _ string, _ *tele.ReplyMarkup) error { return nil }
func TestSupportExperienceSQLDurableNotifications(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	user := supportUser(t, db)
	require.NoError(t, repo.Ticket.Create(ctx, "delivery", user))
	m := supportMessage(t, repo, "delivery", "admin", "1", "Проверьте <VPN> & настройки")
	svc := service.NewSupportService(&config.Config{MiniAppURL: "https://example.test/app", UserDomain: "https://example.test"}, repo, nil)
	n := &supportTestNotifier{failure: true}
	svc.SetNotifier(n)
	require.NoError(t, svc.DeliverSupportNotifications(ctx))
	require.Equal(t, 1, n.calls)
	require.Contains(t, n.text, "&lt;VPN&gt; &amp;")
	require.NoError(t, svc.DeliverSupportNotifications(ctx))
	require.Equal(t, 1, n.calls, "failed attempt respects its retry time")
	var delivered sql.NullTime
	require.NoError(t, db.QueryRow("SELECT delivered_at FROM support_notifications WHERE message_id=$1", m.ID).Scan(&delivered))
	require.False(t, delivered.Valid)
	_, err := db.Exec("UPDATE support_notifications SET next_attempt_at=NOW()-INTERVAL '1 second'")
	require.NoError(t, err)
	claim, err := repo.ClaimSupportNotification(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	duplicate, err := repo.ClaimSupportNotification(ctx)
	require.NoError(t, err)
	require.Nil(t, duplicate, "another worker cannot claim a leased notification")
	require.NoError(t, repo.FinishSupportNotification(ctx, claim, errors.New("offline")))
	_, err = db.Exec("UPDATE support_notifications SET next_attempt_at=NOW()-INTERVAL '1 second'")
	require.NoError(t, err)
	n.failure = false
	require.NoError(t, svc.DeliverSupportNotifications(ctx))
	require.Equal(t, 2, n.calls)
	require.NotNil(t, n.markup.InlineKeyboard[0][0].WebApp)
	require.Equal(t, "https://example.test/app/support?chat=1", n.markup.InlineKeyboard[0][0].WebApp.URL)
	require.NoError(t, svc.DeliverSupportNotifications(ctx))
	require.Equal(t, 2, n.calls, "confirmed notifications aren't resent")
	require.NoError(t, db.QueryRow("SELECT delivered_at FROM support_notifications WHERE message_id=$1", m.ID).Scan(&delivered))
	require.True(t, delivered.Valid)
}

func TestSupportExperienceSQLQueueSearchAndTotals(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	user := supportUser(t, db)
	for i := 0; i < 106; i++ {
		id := fmt.Sprintf("queue-%03d", i)
		require.NoError(t, repo.Ticket.Create(ctx, id, user))
		kind := "user"
		if i%2 == 0 {
			kind = "admin"
		}
		supportMessage(t, repo, id, kind, "1", fmt.Sprintf("Проверка номера %03d", i))
		require.NoError(t, repo.Ticket.UpdateStatus(ctx, id, "closed"))
	}
	page, err := repo.SupportQueue(ctx, "closed", 1, "", false, 0)
	require.NoError(t, err)
	require.Equal(t, 106, page.Total)
	require.Len(t, page.Tickets, 100)
	next, err := repo.SupportQueue(ctx, "closed", 1, "", false, 100)
	require.NoError(t, err)
	require.Equal(t, 106, next.Total)
	require.Len(t, next.Tickets, 6)
	found, err := repo.SupportQueue(ctx, "closed", 1, "номера 001", false, 0)
	require.NoError(t, err)
	require.Equal(t, 1, found.Total)
	require.Equal(t, "queue-001", found.Tickets[0].ID)
	waiting, err := repo.SupportQueue(ctx, "closed", 1, "", true, 0)
	require.NoError(t, err)
	require.Equal(t, 53, waiting.Total)
	found, err = repo.SupportQueue(ctx, "closed", 1, "%_", false, 0)
	require.NoError(t, err)
	require.Zero(t, found.Total, "search treats punctuation literally")
}

func TestSupportExperienceSQLAtomicPersistenceAndAttachmentOwnership(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	user, other := supportUser(t, db), supportUser(t, db)
	require.NoError(t, repo.Ticket.Create(ctx, "safe", user))
	m := supportMessage(t, repo, "safe", "user", user.String(), "Чек")
	_, err := db.Exec("UPDATE ticket_messages SET media_file_id='missing-file' WHERE id=$1", m.ID)
	require.Error(t, err, "an attachment reference requires durable ready metadata")
	require.NoError(t, repo.File.Create(ctx, &repository.File{ID: "private-file", OriginalFilename: "test.txt", MimeType: "text/plain", Size: 4, StorageBackend: "local", StorageKey: "support/private-file"}))
	_, err = db.Exec("UPDATE ticket_messages SET media_file_id='private-file' WHERE id=$1", m.ID)
	require.NoError(t, err)
	owns, err := repo.UserOwnsSupportFile(ctx, user, "private-file")
	require.NoError(t, err)
	require.True(t, owns)
	owns, err = repo.UserOwnsSupportFile(ctx, other, "private-file")
	require.NoError(t, err)
	require.False(t, owns)
	_, err = db.Exec("ALTER TABLE support_notifications ADD CONSTRAINT force_notification_failure CHECK(message_id<0)")
	require.NoError(t, err)
	require.Error(t, repo.Ticket.CreateMessage(ctx, &repository.TicketMessage{TicketID: "safe", SenderType: "admin", SenderID: "1", Text: "must roll back"}))
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM ticket_messages").Scan(&count))
	require.Equal(t, 1, count, "a reply cannot be committed without its durable notification")
}

func TestSupportExperienceSQLUserEndpointsArePrivate(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	owner, other := supportUser(t, db), supportUser(t, db)
	require.NoError(t, repo.Ticket.Create(ctx, "private-ticket", owner))
	m := supportMessage(t, repo, "private-ticket", "admin", "1", "private reply")
	cfg := &config.Config{JWTUserSecret: "test-user-secret", JWTAdminSecret: "test-admin-secret"}
	h := web.NewHandler(cfg, repo, nil, nil, nil, nil, nil, nil, nil)
	token, err := auth.GenerateUserJWT(cfg.JWTUserSecret, other, "")
	require.NoError(t, err)
	request := func(method, path, body string) *http.Request {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "user_token", Value: token})
		return req
	}
	rec := httptest.NewRecorder()
	middleware.UserAuth(cfg.JWTUserSecret, h.HandleGetSupportMessages)(rec, request("GET", "/api/user/support/messages?ticket_id=private-ticket", ""))
	require.Equal(t, 200, rec.Code)
	require.JSONEq(t, "[]", rec.Body.String())
	rec = httptest.NewRecorder()
	middleware.UserAuth(cfg.JWTUserSecret, h.HandleSupportRead)(rec, request("POST", "/api/user/support/read", fmt.Sprintf(`{"through_id":%d}`, m.ID)))
	require.Equal(t, 200, rec.Code)
	state, err := repo.UserSupportState(ctx, owner)
	require.NoError(t, err)
	require.Equal(t, 1, state.UnreadCount)
	rec = httptest.NewRecorder()
	h.HandleGetFile(rec, httptest.NewRequest("GET", "/api/files/private-file", nil))
	require.Equal(t, 401, rec.Code)
	req := request("GET", "/api/files/private-file", "")
	req.SetPathValue("id", "private-file")
	rec = httptest.NewRecorder()
	h.HandleGetFile(rec, req)
	require.Equal(t, 404, rec.Code)
	rec = httptest.NewRecorder()
	middleware.UserAuth(cfg.JWTUserSecret, h.HandleSendSupportMessage)(rec, request("POST", "/api/user/support/messages", `{"text":""}`))
	require.Equal(t, 400, rec.Code)
}
