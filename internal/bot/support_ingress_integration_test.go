package bot

import (
	"context"
	"fmt"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"net/http"
	"os"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/storage"
	"remnawave-fusion/internal/testutil"
	"sync/atomic"
	"testing"
	"time"
)

type supportIngressWire struct {
	telegramCapture
	fileCalls atomic.Int32
}

func (w *supportIngressWire) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/bot123:fixture/getFile" {
		w.fileCalls.Add(1)
	}
	return w.telegramCapture.RoundTrip(r)
}

// Real registered telebot dispatch + PostgreSQL/Redis. Outbound Telegram is a
// capture only: this test is not proof of compatibility with Telegram servers.
func TestSupportIngressBothBotDispatchBeforeDownload(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set; requires owned integration fixture")
	}
	require.Contains(t, []string{"postgres://p011:p011-local-only@postgres:5432/fusion_p011?sslmode=disable&connect_timeout=3", "postgres://p012:p012-local-only@postgres:5432/fusion_p012?sslmode=disable&connect_timeout=3"}, os.Getenv("INTEGRATION_DATABASE_URL"))
	db := testutil.Postgres(t)
	repo := repository.New(db)
	ctx := context.Background()
	t.Chdir(t.TempDir())
	store, err := storage.NewManager(&config.Config{})
	require.NoError(t, err)
	cfg := &config.Config{SupportUploadDailyMB: 1, SupportGroupID: -99}
	now := time.Date(2028, 2, 29, 12, 0, 0, 0, time.UTC)
	svc := service.NewSupportService(cfg, repo, store, func() time.Time { return now })
	services := &service.Services{Support: svc}
	sm := state.New(os.Getenv("INTEGRATION_REDIS_ADDR"))
	t.Cleanup(func() { sm.Client().Close() })
	wire := &supportIngressWire{}
	b, err := tele.NewBot(tele.Settings{Token: "123:fixture", Offline: true, Synchronous: true, Client: &http.Client{Transport: wire, Timeout: time.Second}, OnError: func(err error, _ tele.Context) { t.Errorf("dispatch: %v", err) }})
	require.NoError(t, err)
	h := NewHandler(cfg, repo, services, nil, sm, b, nil)
	h.Register()
	admin := &repository.AdminUser{Login: "fixture", PasswordHash: "unused", Role: "admin", Name: "Fixture", TelegramID: 77}
	require.NoError(t, repo.AdminUser.Create(ctx, admin))
	for range 15 {
		require.NoError(t, repo.ReserveSupportIngress(ctx, fmt.Sprintf("admin:%d", admin.ID), 0, 1<<20, now))
	}
	require.NoError(t, sm.Set(77, "admin_reply_ticket", "shared"))
	b.ProcessUpdate(tele.Update{ID: 10, Message: &tele.Message{ID: 1, Sender: &tele.User{ID: 77}, Chat: &tele.Chat{ID: 77, Type: tele.ChatPrivate}, Document: &tele.Document{File: tele.File{FileID: "fixture-file", FileSize: 10}, FileName: "test.txt"}}})
	support := &SupportBotService{app: &container.Container{Config: cfg, Repo: repo, Services: services, State: sm}, teleBot: b}
	support.registerHandlers()
	b.ProcessUpdate(tele.Update{ID: 11, Message: &tele.Message{ID: 2, Sender: &tele.User{ID: 77}, Chat: &tele.Chat{ID: -99, Type: tele.ChatSuperGroup}, ThreadID: 1, Document: &tele.Document{File: tele.File{FileID: "fixture-file", FileSize: 10}, FileName: "test.txt"}}})
	user, err := repo.User.EnsureUserTelegram(ctx, 88, "unpaid")
	require.NoError(t, err)
	require.NoError(t, repo.ReserveSupportUploadAt(ctx, user.ID, 1<<20, 1<<20, now))
	b.ProcessUpdate(tele.Update{ID: 12, Message: &tele.Message{ID: 3, Sender: &tele.User{ID: 88}, Chat: &tele.Chat{ID: 88, Type: tele.ChatPrivate}, Document: &tele.Document{File: tele.File{FileID: "fixture-file", FileSize: 10}, FileName: "test.txt"}}})
	require.Zero(t, wire.fileCalls.Load(), "no getFile after shared actor limit, in either bot")
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&count))
	require.Zero(t, count)
}
