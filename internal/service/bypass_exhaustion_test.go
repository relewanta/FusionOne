package service

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
)

type exhaustionNotifier struct {
	notifier.Notifier
	mu       sync.Mutex
	fail     bool
	attempts int
	messages []string
	links    []string
}

func (n *exhaustionNotifier) SendWithMarkup(_ context.Context, _ uuid.UUID, text string, markup *tele.ReplyMarkup) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.attempts++
	if n.fail {
		return errors.New("temporary Telegram outage")
	}
	n.messages = append(n.messages, text)
	if markup != nil {
		n.links = append(n.links, markup.InlineKeyboard[0][0].WebApp.URL)
	}
	return nil
}
func newExhaustionFixture(t *testing.T) (*sql.DB, *repository.Repository, *BypassService, *testBypassPanel, *exhaustionNotifier, uuid.UUID) {
	t.Helper()
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,expire_at,devices_count,tariff_id,is_active) VALUES($1,$2,3,$3,TRUE)`, id, time.Now().UTC().Add(48*time.Hour).Truncate(time.Second), uuid.MustParse("00000000-0000-0000-0000-000000000001"))
	require.NoError(t, err)
	require.NoError(t, repo.Bypass.SaveConfig(ctx, repository.BypassConfig{Enabled: true, SquadIDs: []uuid.UUID{uuid.New()}}))
	panel := &testBypassPanel{}
	notif := &exhaustionNotifier{}
	svc := NewBypassService(repo, panel, notif)
	svc.topupURL = "https://account.example.test/app/billing?target=bypass"
	creditExhaustionFixture(t, repo, svc, id, 10e9)
	return db, repo, svc, panel, notif, id
}
func creditExhaustionFixture(t *testing.T, repo *repository.Repository, svc *BypassService, id uuid.UUID, bytes int64) {
	t.Helper()
	ctx := context.Background()
	tx := uuid.NewString()
	require.NoError(t, repo.Bypass.CreateInvoice(ctx, tx, id, repository.BypassPackage{ID: uuid.MustParse("10000000-0000-4000-8000-000000000010"), Price: 10, TrafficBytes: bytes}, "test"))
	_, err := repo.Payment.MarkPaid(ctx, tx)
	require.NoError(t, err)
	require.NoError(t, svc.Fulfill(ctx, tx, id))
}
func observeExhaustion(panel *testBypassPanel, used, lifetime int64, status string) {
	panel.mu.Lock()
	defer panel.mu.Unlock()
	panel.user.UsedBytes = used
	panel.user.LifetimeBytes = lifetime
	panel.user.Status = status
}
func notificationCount(t *testing.T, db *sql.DB, where string) int {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM bypass_exhaustion_notifications "+where).Scan(&count))
	return count
}

func TestPostgresBypassExhaustionDisablesAndNotifiesOncePerQuota(t *testing.T) {
	db, repo, svc, panel, notif, id := newExhaustionFixture(t)
	ctx := context.Background()
	require.Equal(t, 0, panel.updates, "Create already installs the exact native quota")
	observeExhaustion(panel, 3e9, 3e9, "ACTIVE")
	require.NoError(t, svc.Sync(ctx, id))
	require.Zero(t, panel.updates, "Polling must not PATCH ACTIVE repeatedly")
	observeExhaustion(panel, 10e9, 10e9, "LIMITED")
	require.NoError(t, svc.Sync(ctx, id))
	require.False(t, panel.state.Active)
	view, err := svc.View(ctx, id)
	require.NoError(t, err)
	require.Zero(t, view.RemainingBytes)
	require.Equal(t, 1, notificationCount(t, db, ""))
	require.Empty(t, notif.messages)
	// Multiple delivery processes and a restart still observe the durable delivery mark.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- svc.DeliverExhaustionNotifications(ctx) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	restarted := NewBypassService(repo, panel, notif)
	require.NoError(t, restarted.DeliverExhaustionNotifications(ctx))
	require.Len(t, notif.messages, 1)
	require.Contains(t, notif.messages[0], "Обычные серверы продолжают работать, пока действует основная подписка")
	require.Equal(t, []string{svc.topupURL}, notif.links)
	require.NoError(t, svc.Sync(ctx, id))
	require.NoError(t, svc.DeliverExhaustionNotifications(ctx))
	require.Len(t, notif.messages, 1)
	creditExhaustionFixture(t, repo, svc, id, 50e9)
	require.True(t, panel.state.Active)
	require.Equal(t, int64(60e9), panel.state.LimitBytes)
	observeExhaustion(panel, 60e9, 60e9, "LIMITED")
	require.NoError(t, svc.Sync(ctx, id))
	require.NoError(t, svc.DeliverExhaustionNotifications(ctx))
	require.Len(t, notif.messages, 2)
	u, err := repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, u.IsActive)
	require.True(t, u.ExpireAt.Time.After(time.Now()))
}

func TestPostgresBypassLimitedStatusWithLaggingCountersAndNewCredit(t *testing.T) {
	db, repo, svc, panel, _, id := newExhaustionFixture(t)
	ctx := context.Background()
	observeExhaustion(panel, 9e9, 9e9, "LIMITED")
	require.NoError(t, svc.Sync(ctx, id))
	account, err := repo.Bypass.Account(ctx, id, false)
	require.NoError(t, err)
	require.Equal(t, int64(10e9), account.UsedBytes)
	require.Equal(t, int64(9e9), account.ObservedBytes)
	require.False(t, panel.state.Active)
	require.Equal(t, 1, notificationCount(t, db, ""))
	// DISABLED with the same lagging counters is not an operator counter rollback.
	require.NoError(t, svc.Sync(ctx, id))
	require.False(t, panel.state.Active)
	creditExhaustionFixture(t, repo, svc, id, 50e9)
	require.True(t, panel.state.Active)
	require.Equal(t, int64(60e9), panel.state.LimitBytes, "No lost GB or free GB while the final counters lag")
	require.NoError(t, svc.Sync(ctx, id))
	require.Equal(t, int64(60e9), panel.state.LimitBytes)
	observeExhaustion(panel, 10e9, 10e9, "ACTIVE")
	require.NoError(t, svc.Sync(ctx, id))
	require.Equal(t, int64(60e9), panel.state.LimitBytes)
	view, err := svc.View(ctx, id)
	require.NoError(t, err)
	require.Equal(t, int64(50e9), view.RemainingBytes)
	observeExhaustion(panel, 8e9, 8e9, "ACTIVE")
	require.ErrorContains(t, svc.Sync(ctx, id), "уменьшился")
	require.False(t, panel.state.Active)
}

func TestPostgresBypassExhaustionDeliveryRetryAndSupersession(t *testing.T) {
	db, repo, svc, panel, notif, id := newExhaustionFixture(t)
	ctx := context.Background()
	observeExhaustion(panel, 10e9, 10e9, "LIMITED")
	require.NoError(t, svc.Sync(ctx, id))
	notif.fail = true
	require.NoError(t, svc.DeliverExhaustionNotifications(ctx))
	require.Empty(t, notif.messages)
	require.Equal(t, 1, notif.attempts)
	require.NoError(t, svc.DeliverExhaustionNotifications(ctx))
	require.Equal(t, 1, notif.attempts, "Failed deliveries back off instead of spamming")
	view, err := svc.View(ctx, id)
	require.NoError(t, err)
	require.Zero(t, view.RemainingBytes)
	require.False(t, panel.state.Active, "Telegram outage cannot delay quota enforcement")
	notif.fail = false
	_, err = db.Exec("UPDATE bypass_exhaustion_notifications SET next_attempt_at=NOW()-INTERVAL '1 second'")
	require.NoError(t, err)
	restarted := NewBypassService(repo, panel, notif)
	require.NoError(t, restarted.DeliverExhaustionNotifications(ctx))
	require.Len(t, notif.messages, 1)
	require.Equal(t, 1, notificationCount(t, db, "WHERE sent_at IS NOT NULL"))
	creditExhaustionFixture(t, repo, svc, id, 50e9)
	observeExhaustion(panel, 60e9, 60e9, "LIMITED")
	require.NoError(t, svc.Sync(ctx, id))
	require.Equal(t, 1, notificationCount(t, db, "WHERE sent_at IS NULL AND cancelled_at IS NULL"))
	creditExhaustionFixture(t, repo, svc, id, 10e9)
	require.NoError(t, svc.DeliverExhaustionNotifications(ctx))
	require.Len(t, notif.messages, 1, "A top-up cancels a stale unsent notice")
	require.Equal(t, 1, notificationCount(t, db, "WHERE cancelled_at IS NOT NULL"))
}

func TestPostgresBypassExhaustionObservationSurvivesDisableRetry(t *testing.T) {
	db, repo, svc, panel, notif, id := newExhaustionFixture(t)
	ctx := context.Background()
	observeExhaustion(panel, 10e9, 10e9, "LIMITED")
	panel.failUpdate = true
	require.Error(t, svc.Sync(ctx, id))
	account, err := repo.Bypass.Account(ctx, id, false)
	require.NoError(t, err)
	require.True(t, account.Dirty)
	require.Equal(t, int64(10e9), account.UsedBytes)
	view, err := svc.View(ctx, id)
	require.NoError(t, err)
	require.Zero(t, view.RemainingBytes, "Fresh consumption cannot be hidden by a failed quota PATCH")
	require.Equal(t, 1, notificationCount(t, db, ""))
	require.NoError(t, svc.DeliverExhaustionNotifications(ctx))
	require.Len(t, notif.messages, 1)
	panel.failUpdate = false
	require.NoError(t, svc.Sync(ctx, id))
	require.False(t, panel.state.Active)
	account, err = repo.Bypass.Account(ctx, id, false)
	require.NoError(t, err)
	require.False(t, account.Dirty)
	require.Equal(t, 1, notificationCount(t, db, ""))
	require.NoError(t, svc.DeliverExhaustionNotifications(ctx))
	require.Len(t, notif.messages, 1)
}

type slowBypassUpdate struct{ *testBypassPanel }

func (p *slowBypassUpdate) Update(ctx context.Context, _ int, _ BypassPanelState) error {
	<-ctx.Done()
	return ctx.Err()
}
func TestPostgresBypassPanelTimeoutStillCommitsExhaustion(t *testing.T) {
	db, repo, svc, panel, _, id := newExhaustionFixture(t)
	ctx := context.Background()
	observeExhaustion(panel, 10e9, 10e9, "LIMITED")
	svc.panel = &slowBypassUpdate{panel}
	require.ErrorIs(t, svc.Sync(ctx, id), context.DeadlineExceeded)
	account, err := repo.Bypass.Account(ctx, id, false)
	require.NoError(t, err)
	require.Equal(t, int64(10e9), account.UsedBytes)
	require.True(t, account.Dirty)
	require.Equal(t, 1, notificationCount(t, db, ""), "A panel-write timeout must not roll back the observed exhaustion or its notice")
}
