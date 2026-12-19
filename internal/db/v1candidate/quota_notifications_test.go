package v1candidate

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func noticeWorker() context.Context {
	return actor.WithContext(context.Background(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "fixture-notice-worker"})
}
func TestExhaustionQueueSQLAtomicReplayConcurrentLeaseAndRestartFence(t *testing.T) {
	db, s, v, now := quotaObservationFixture(t)
	s.SetCounterAuthority(quotaFixtureAuthority{})
	v.Sample.RawLifetime = 10_050_000_000
	v.Sample.PeriodCounter = v.Sample.RawLifetime
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.ObserveCounter(context.Background(), v, false); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	q, err := NewExhaustionQueue(s, "fixture-notice-worker", time.Minute, time.Second, time.Minute)
	require.NoError(t, err)
	_, err = q.Claim(context.Background(), 2)
	require.ErrorIs(t, err, actor.ErrForbidden)
	claims, err := q.Claim(noticeWorker(), 2)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	old := claims[0]
	none, err := q.Claim(noticeWorker(), 2)
	require.NoError(t, err)
	require.Empty(t, none)
	*now = now.Add(61 * time.Second)
	restarted, err := NewExhaustionQueue(s, "fixture-notice-worker", time.Minute, time.Second, time.Minute)
	require.NoError(t, err)
	claims, err = restarted.Claim(noticeWorker(), 2)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	require.NotEqual(t, old.Lease, claims[0].Lease)
	require.EqualValues(t, 2, claims[0].Attempts)
	require.Equal(t, old.OriginalDueAt, claims[0].OriginalDueAt)
	require.ErrorIs(t, q.Finish(noticeWorker(), old, true, false, time.Time{}), ErrVPNStale)
	require.NoError(t, restarted.Finish(noticeWorker(), claims[0], true, false, time.Time{}))
	var count, money int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM quota_exhaustion_notifications),(SELECT count(*) FROM financial_events)`).Scan(&count, &money))
	require.Equal(t, 1, count)
	require.Equal(t, 1, money)
	_, err = db.Exec(`DELETE FROM quota_exhaustion_notifications`)
	require.Error(t, err)
}

type exhaustionFixturePrefs struct {
	prefs repository.NotificationPreferences
}

func (p exhaustionFixturePrefs) NotificationPreferences(context.Context, uuid.UUID) (repository.NotificationPreferences, error) {
	return p.prefs, nil
}

type exhaustionFixtureNotifier struct {
	notifier.Notifier
	send func(context.Context, uuid.UUID) error
}

func (n exhaustionFixtureNotifier) SendWithMarkup(ctx context.Context, id uuid.UUID, _ string, _ *tele.ReplyMarkup) error {
	return n.send(ctx, id)
}
func exhaustedNativeFixture(t *testing.T) (quotaNativeFixture, *ExhaustionQueue) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	_, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 0, "notice_open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 10_050_000_000, 10_050_000_000, 10_000_000_000, "notice_spent"), false)
	require.NoError(t, err)
	q, err := NewExhaustionQueue(f.s, "fixture-notice-worker", time.Minute, time.Second, time.Minute)
	require.NoError(t, err)
	return f, q
}
func TestExhaustionDeliverySQLSlowSendUnlockedLostReplyRetryNoMoney(t *testing.T) {
	f, q := exhaustedNativeFixture(t)
	drainQuotaFixture(t, &f)
	f.db.SetMaxOpenConns(1)
	entered := make(chan struct{})
	release := make(chan struct{})
	var sends atomic.Int64
	sender := exhaustionFixtureNotifier{send: func(ctx context.Context, owner uuid.UUID) error {
		tx, err := f.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		var n int
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE NOWAIT`, owner).Scan(&n)
		tx.Rollback()
		if err != nil {
			return err
		}
		if sends.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
				return errors.New("fixture_delivery_response_lost")
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}}
	prefs := exhaustionFixturePrefs{repository.DefaultNotificationPreferences()}
	deliver, err := service.NewExhaustionDelivery(q, prefs, sender, func(context.Context, uuid.UUID) error { return nil }, "fixture-notice-worker", 1, 2*time.Second, "")
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- deliver.Run(noticeWorker()) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("sender did not start without DB connection/row lock")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var n int
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id=$1`, f.owner).Scan(&n))
	close(release)
	require.ErrorIs(t, <-done, service.ErrExhaustionPending)
	*f.now = f.now.Add(2 * time.Second)
	restart, err := service.NewExhaustionDelivery(q, prefs, sender, func(context.Context, uuid.UUID) error { return nil }, "fixture-notice-worker", 1, 2*time.Second, "")
	require.NoError(t, err)
	require.NoError(t, restart.Run(noticeWorker()))
	require.EqualValues(t, 2, sends.Load())
	var delivered, grants, money int
	require.NoError(t, f.db.QueryRow(`SELECT (SELECT count(*) FROM quota_exhaustion_notifications WHERE delivered_at IS NOT NULL),(SELECT count(*) FROM bypass_grants),(SELECT count(*) FROM financial_events)`).Scan(&delivered, &grants, &money))
	require.Equal(t, 1, delivered)
	require.Equal(t, 1, grants)
	require.Equal(t, 2, money)
}
func TestExhaustionDeliverySQLTerminalPendingPreferencesAndTopupCancel(t *testing.T) {
	f, q := exhaustedNativeFixture(t)
	var sends atomic.Int64
	prefs := exhaustionFixturePrefs{repository.DefaultNotificationPreferences()}
	sender := exhaustionFixtureNotifier{send: func(context.Context, uuid.UUID) error { sends.Add(1); return nil }}
	delivery, err := service.NewExhaustionDelivery(q, prefs, sender, func(context.Context, uuid.UUID) error { return nil }, "fixture-notice-worker", 1, time.Second, "")
	require.NoError(t, err)
	require.ErrorIs(t, delivery.Run(noticeWorker()), service.ErrExhaustionPending)
	require.Zero(t, sends.Load(), "counter exhaustion does not prove terminal disable")
	drainQuotaFixture(t, &f)
	*f.now = f.now.Add(2 * time.Second)
	// Explicit synthetic post-topup ledger fixture; real paid no-debt path remains
	// covered by the unchanged source-mapped grant tests and P056/P060 evidence.
	exec(t, f.db, `INSERT INTO bypass_grants(id,user_id,source_kind,source_ref,credited_bytes,allocated_used_bytes,refunded_unused_bytes,actor,reason) VALUES($1,$2,'operator','fixture-notice-refill',10000000000,0,0,'fixture','synthetic-state')`, id(2980), f.owner)
	exec(t, f.db, `UPDATE bypass_accounts SET credited_bytes=credited_bytes+10000000000 WHERE user_id=$1`, f.owner)
	require.NoError(t, delivery.Run(noticeWorker()))
	require.Zero(t, sends.Load())
	var cancelled int
	var remaining int64
	require.NoError(t, f.db.QueryRow(`SELECT (SELECT count(*) FROM quota_exhaustion_notifications WHERE cancelled_at IS NOT NULL),credited_bytes-billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&cancelled, &remaining))
	require.Equal(t, 1, cancelled)
	require.EqualValues(t, 10_000_000_000, remaining)
}
func TestExhaustionDeliverySQLOptoutAndQuietHours(t *testing.T) {
	for _, kind := range []string{"optout", "quiet"} {
		t.Run(kind, func(t *testing.T) {
			f, q := exhaustedNativeFixture(t)
			drainQuotaFixture(t, &f)
			prefs := repository.DefaultNotificationPreferences()
			if kind == "optout" {
				prefs.Traffic = false
			} else {
				prefs.QuietHours = true
				prefs.Timezone = "UTC"
				prefs.QuietStart = f.now.UTC().Hour()
				prefs.QuietEnd = (prefs.QuietStart + 1) % 24
			}
			var sends atomic.Int64
			delivery, err := service.NewExhaustionDelivery(q, exhaustionFixturePrefs{prefs}, exhaustionFixtureNotifier{send: func(context.Context, uuid.UUID) error { sends.Add(1); return nil }}, func(context.Context, uuid.UUID) error { return nil }, "fixture-notice-worker", 1, time.Second, "")
			require.NoError(t, err)
			err = delivery.Run(noticeWorker())
			if kind == "quiet" {
				require.ErrorIs(t, err, service.ErrExhaustionPending)
			} else {
				require.NoError(t, err)
			}
			require.Zero(t, sends.Load())
			var cancelled bool
			var next time.Time
			require.NoError(t, f.db.QueryRow(`SELECT cancelled_at IS NOT NULL,next_attempt_at FROM quota_exhaustion_notifications`).Scan(&cancelled, &next))
			require.Equal(t, kind == "optout", cancelled)
			if kind == "quiet" {
				require.True(t, next.After(*f.now))
			}
		})
	}
}
