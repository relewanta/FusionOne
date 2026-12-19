package r1profile

import (
	"database/sql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"io"
	"net/http"
	"os"
	"remnawave-fusion/internal/bot"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
	"strings"
	"sync"
	"testing"
	"time"
)

type assemblyTelegram struct {
	mu     sync.Mutex
	bodies []string
	paths  []string
}

func (c *assemblyTelegram) RoundTrip(r *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.bodies = append(c.bodies, string(raw))
	c.paths = append(c.paths, r.URL.Path)
	c.mu.Unlock()
	result := `true`
	if strings.Contains(r.URL.Path, "sendMessage") || strings.Contains(r.URL.Path, "editMessage") {
		result = `{"message_id":1,"chat":{"id":77,"type":"private"},"text":"fixture"}`
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":` + result + `}`)), Request: r}, nil
}
func (c *assemblyTelegram) take() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := strings.Join(c.bodies, "\n")
	c.bodies = nil
	return s
}
func (c *assemblyTelegram) takePaths() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := strings.Join(c.paths, "\n")
	c.paths = nil
	return s
}
func TestAssembledRestoreBotRegisterProcessUpdatePrimaryAndCurrentRole(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	db := testutil.Postgres(t)
	repo := repository.New(db)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	now := time.Now().UTC().Truncate(time.Second)
	epoch := uuid.NewString()
	clock := func() time.Time { return now }
	skew := time.Second
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
	require.NoError(t, err)
	cfg := &config.Config{JWTAdminSecret: "synthetic-assembly-admin-session-key", JWTUserSecret: "synthetic-assembly-user-session-key"}
	wire := &assemblyTelegram{}
	telegram, err := tele.NewBot(tele.Settings{Token: "123:fixture", Offline: true, Synchronous: true, Client: &http.Client{Transport: wire}, OnError: func(err error, _ tele.Context) { t.Errorf("synthetic dispatch: %v", err) }})
	require.NoError(t, err)
	telegram.Me = &tele.User{ID: 123, Username: "fixture_bot"}
	capture := &assemblyOTP{}
	authService := service.NewAuthService(repo, sm, capture, nil)
	links := service.NewAccountLinkService(repo, sm, nil, nil)
	services := &service.Services{Auth: authService, AccountLink: links, Support: service.NewSupportService(cfg, repo, nil)}
	c := SessionConfig{Primary: f.DB, VerifiedSkew: &skew, Now: clock, Config: cfg, Repo: repo, Auth: authService, Links: links,
		Web: web.NewHandler(cfg, repo, services, nil, nil, sm, telegram, nil, nil), Admin: admin.NewHandler(cfg, repo, services, nil, sm, capture), Bot: bot.NewHandler(cfg, repo, services, nil, sm, telegram, nil)}
	runtime, err := AssembleSessions(c)
	require.NoError(t, err)
	owner, err := repo.User.EnsureUserEmail(t.Context(), uuid.NewString()+"@example.test")
	require.NoError(t, err)
	staff := &repository.AdminUser{Login: "assembly-fixture", PasswordHash: "unused", Role: "admin", Name: "Fixture", TelegramID: 77}
	require.NoError(t, repo.AdminUser.Create(t.Context(), staff))
	const ticket = "assembly-ticket"
	const secret = "ASSEMBLY-PRIVATE-TICKET-TEXT"
	require.NoError(t, repo.Settings.Set(t.Context(), "support_channel", "both"))
	require.NoError(t, repo.Ticket.Create(t.Context(), ticket, owner.ID))
	require.NoError(t, repo.Ticket.CreateMessage(t.Context(), &repository.TicketMessage{TicketID: ticket, SenderType: "user", SenderID: owner.ID.String(), Text: secret}))
	callback := func(sender int64, endpoint, data string) {
		telegram.ProcessUpdate(tele.Update{ID: 1, Callback: &tele.Callback{ID: "fixture", Sender: &tele.User{ID: sender}, Message: &tele.Message{ID: 1, Chat: &tele.Chat{ID: sender, Type: tele.ChatPrivate}}, Data: "\f" + endpoint + "|" + data}})
	}
	callback(77, "admin_ticket_view", ticket)
	require.Contains(t, wire.take(), secret, "positive path proves actual registered handler")
	scoped, err := links.WithR1RestoreSessions(runtime.Reader, clock)
	require.NoError(t, err)
	token, err := scoped.GenerateTelegramLinkToken(t.Context(), owner.ID)
	require.NoError(t, err)
	require.NoError(t, sm.Set(99, "confirm_tg_link", epoch+"|"+token))
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	require.NoError(t, err)
	for _, endpoint := range []string{"admin_ticket_view", "admin_ticket_close", "confirm_link_exec"} {
		sender := int64(77)
		if endpoint == "confirm_link_exec" {
			sender = 99
		}
		callback(sender, endpoint, ticket)
		response := wire.take()
		require.Contains(t, response, "Сервис восстанавливается")
		require.NotContains(t, response, secret)
	}
	for _, media := range []bool{false, true} {
		message := &tele.Message{ID: 2, Sender: &tele.User{ID: 99}, Chat: &tele.Chat{ID: 99, Type: tele.ChatPrivate}, Text: "restored pending text"}
		if media {
			message.Text = ""
			message.Document = &tele.Document{File: tele.File{FileID: "fixture", FileSize: 10}, FileName: "fixture.txt"}
		}
		telegram.ProcessUpdate(tele.Update{ID: 2, Message: message})
		require.Contains(t, wire.take(), "Сервис восстанавливается")
	}
	stateName, data := sm.Get(99)
	require.Equal(t, "confirm_tg_link", stateName)
	require.Equal(t, epoch+"|"+token, data)
	existing, err := repo.Ticket.GetByID(t.Context(), ticket)
	require.NoError(t, err)
	require.Equal(t, "open", existing.Status)
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1,recovery_hold=false WHERE singleton`, uuid.NewString())
	require.NoError(t, err)
	callback(99, "confirm_link_exec", "")
	_ = wire.take()
	_, err = repo.User.GetByTelegramID(t.Context(), 99)
	require.ErrorIs(t, err, sql.ErrNoRows, "old restored pending link cannot create identity via actual dispatch")
	callback(77, "admin_ticket_close", ticket)
	_ = wire.take()
	existing, err = repo.Ticket.GetByID(t.Context(), ticket)
	require.NoError(t, err)
	require.Equal(t, "closed", existing.Status)
	require.NoError(t, repo.Ticket.UpdateStatus(t.Context(), ticket, "open"))
	_, err = db.Exec(`UPDATE admin_users SET role='viewer' WHERE id=$1`, staff.ID)
	require.NoError(t, err)
	callback(77, "admin_ticket_close", ticket)
	require.NotContains(t, wire.take(), secret)
	existing, err = repo.Ticket.GetByID(t.Context(), ticket)
	require.NoError(t, err)
	require.Equal(t, "open", existing.Status, "current role remains required after fresh epoch")
	require.NoError(t, f.DB.Close())
	callback(77, "admin_ticket_close", ticket)
	require.Contains(t, wire.take(), "Сервис восстанавливается")
}
