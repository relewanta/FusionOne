package service

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"strings"
	"testing"
	"time"
)

func notificationFixture(t *testing.T) (*sql.DB, *repository.Repository, *CustomerNotificationService, *exhaustionNotifier, uuid.UUID) {
	t.Helper()
	db := bypassTestDB(t)
	repo := repository.New(db)
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,expire_at,onboarding_completed) VALUES($1,NOW()+INTERVAL '2 hours',TRUE)`, id)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO payments(transaction_id,user_id,status,created_at) VALUES('old',$1,'fulfilled',NOW()-INTERVAL '10 days')`, id)
	require.NoError(t, err)
	n := &exhaustionNotifier{}
	service := NewCustomerNotificationService(repo, &config.Config{MiniAppURL: "https://account.example.test/app", UserDomain: "https://account.example.test"}, n)
	return db, repo, service, n, id
}
func TestCustomerNotificationRetriesAndNeverReplaysDelivered(t *testing.T) {
	db, repo, s, n, _ := notificationFixture(t)
	ctx := context.Background()
	n.fail = true
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	require.NoError(t, s.Process(ctx))
	require.Equal(t, 1, n.attempts)
	require.Empty(t, n.messages)
	n.fail = false
	_, err := db.Exec(`UPDATE notification_outbox SET next_attempt_at=NOW()-INTERVAL '1 second'`)
	require.NoError(t, err)
	require.NoError(t, s.Process(ctx))
	require.NoError(t, s.Process(ctx))
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	require.NoError(t, s.Process(ctx))
	require.Len(t, n.messages, 1)
	require.Contains(t, n.links[0], "/app/billing?notice=")
}
func TestCustomerNotificationCancelsAfterRenewalOrOptOut(t *testing.T) {
	for _, mode := range []string{"renewal", "opt-out"} {
		t.Run(mode, func(t *testing.T) {
			db, repo, s, n, id := notificationFixture(t)
			ctx := context.Background()
			require.NoError(t, repo.QueueCustomerNotifications(ctx))
			if mode == "renewal" {
				_, err := db.Exec(`UPDATE users SET expire_at=NOW()+INTERVAL '30 days' WHERE id=$1`, id)
				require.NoError(t, err)
			} else {
				p := repository.DefaultNotificationPreferences()
				p.Reminders = false
				require.NoError(t, repo.SaveNotificationPreferences(ctx, id, p))
			}
			require.NoError(t, s.Process(ctx))
			require.Empty(t, n.messages)
			var cancelled int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM notification_outbox WHERE cancelled_at IS NOT NULL`).Scan(&cancelled))
			require.Equal(t, 1, cancelled)
		})
	}
}
func TestCustomerNotificationTrialAndMarketingSeparation(t *testing.T) {
	db, repo, s, n, id := notificationFixture(t)
	ctx := context.Background()
	_, err := db.Exec(`DELETE FROM payments`)
	require.NoError(t, err)
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	require.NoError(t, s.Process(ctx))
	require.Len(t, n.messages, 1)
	require.Contains(t, n.messages[0], "Пробный период")
	_, err = db.Exec(`UPDATE users SET expire_at=NOW()-INTERVAL '8 days' WHERE id=$1`, id)
	require.NoError(t, err)
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	require.NoError(t, s.Process(ctx))
	require.Len(t, n.messages, 1)
	p := repository.DefaultNotificationPreferences()
	p.Marketing = true
	require.NoError(t, repo.SaveNotificationPreferences(ctx, id, p))
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	p, err = repo.NotificationPreferences(ctx, id)
	require.NoError(t, err)
	p.Marketing = false
	require.NoError(t, repo.SaveNotificationPreferences(ctx, id, p))
	require.NoError(t, s.Process(ctx))
	require.Len(t, n.messages, 1)
}
func TestNotificationQuietHoursAndSafeCopy(t *testing.T) {
	p := repository.DefaultNotificationPreferences()
	p.QuietHours = true
	now := time.Date(2026, 10, 18, 20, 0, 0, 0, time.UTC)
	next := NextNotificationTime(now, p)
	require.Equal(t, time.Date(2026, 10, 19, 6, 0, 0, 0, time.UTC), next.UTC())
	p.QuietHours = false
	require.True(t, NextNotificationTime(now, p).Equal(now))
	scenario := repository.NotificationScenario{Body: "Дата {date}, время {time}; {remaining_gb} ГБ. <script>bad</script>"}
	text := NotificationText(scenario, p, now, 1500000000)
	require.Contains(t, text, "1,5 ГБ")
	require.Contains(t, text, "&lt;script&gt;")
	require.Empty(t, NotificationURL("https://user:password@example.test/app", "billing", "", true))
	require.Empty(t, NotificationURL("javascript:alert(1)", "home", "", true))
	link := NotificationURL("https://account.example.test", "support", "notice", false)
	require.Contains(t, link, "chat=1")
	require.Contains(t, link, "section=help")
	require.False(t, strings.Contains(text, "<script>"))
}
func TestLowTrafficWarningUsesLastTopupAndSurvivesRestarts(t *testing.T) {
	db, repo, bypass, panel, n, id := newExhaustionFixture(t)
	ctx := context.Background()
	// This test isolates low-quota notices from the purchase confirmations.
	_, err := db.Exec(`UPDATE notification_outbox SET delivered_at=NOW() WHERE kind LIKE 'purchase_%'`)
	require.NoError(t, err)
	observeExhaustion(panel, 9e9, 9e9, "ACTIVE")
	require.NoError(t, bypass.Sync(ctx, id))
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	s := NewCustomerNotificationService(repo, &config.Config{MiniAppURL: "https://account.example.test/app"}, n)
	require.NoError(t, s.Process(ctx))
	require.NoError(t, s.Process(ctx))
	require.Len(t, n.messages, 1)
	require.Contains(t, n.messages[0], "1,0 ГБ")
	creditExhaustionFixture(t, repo, bypass, id, 10e9)
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM notification_outbox WHERE kind='bypass_low'`).Scan(&count))
	require.Equal(t, 1, count, "another top-up must not immediately warn because counters are cumulative")
	p := repository.DefaultNotificationPreferences()
	p.Traffic = false
	require.NoError(t, repo.SaveNotificationPreferences(ctx, id, p))
	observeExhaustion(panel, 20e9, 20e9, "LIMITED")
	require.NoError(t, bypass.Sync(ctx, id))
	require.NoError(t, bypass.DeliverExhaustionNotifications(ctx))
	require.Len(t, n.messages, 1, "traffic opt-out also applies to exhaustion")
}
func TestSupportOptOutKeepsReplyUnreadInCabinet(t *testing.T) {
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id) VALUES($1)`, id)
	require.NoError(t, err)
	require.NoError(t, repo.Ticket.Create(ctx, "ticket", id))
	reply := &repository.TicketMessage{TicketID: "ticket", SenderType: "admin", SenderID: "1", Text: "Мы ответили"}
	require.NoError(t, repo.Ticket.CreateMessage(ctx, reply))
	p := repository.DefaultNotificationPreferences()
	p.Support = false
	require.NoError(t, repo.SaveNotificationPreferences(ctx, id, p))
	n := &exhaustionNotifier{}
	s := NewSupportService(&config.Config{}, repo, nil)
	s.SetNotifier(n)
	require.NoError(t, s.DeliverSupportNotifications(ctx))
	require.Empty(t, n.messages)
	state, err := repo.UserSupportState(ctx, id)
	require.NoError(t, err)
	require.Equal(t, 1, state.UnreadCount)
	var cancelled int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM support_notifications WHERE cancelled_at IS NOT NULL`).Scan(&cancelled))
	require.Equal(t, 1, cancelled)
}
