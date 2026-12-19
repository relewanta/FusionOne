package repository

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
	"time"
)

func TestCustomerNotificationQueueSkipsOldThresholdsAndPages(t *testing.T) {
	db, repo := integrityDB(t)
	ctx := context.Background()
	_, err := db.Exec(`INSERT INTO users(id,expire_at,onboarding_completed) SELECT gen_random_uuid(),NOW()+INTERVAL '2 hours',TRUE FROM generate_series(1,601)`)
	require.NoError(t, err)
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM notification_outbox WHERE kind='trial_3h'`).Scan(&count))
	require.Equal(t, 601, count)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM notification_outbox WHERE kind<>'trial_3h'`).Scan(&count))
	require.Zero(t, count)
	var wg sync.WaitGroup
	keys := make(chan string, 601)
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				n, err := repo.ClaimCustomerNotification(ctx)
				if err != nil {
					errs <- err
					return
				}
				if n == nil {
					return
				}
				keys <- n.Key
			}
		}()
	}
	wg.Wait()
	close(keys)
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	unique := map[string]bool{}
	for key := range keys {
		require.False(t, unique[key], key)
		unique[key] = true
	}
	require.Len(t, unique, 601)
}
func TestNotificationPreferencesRevisionConsentAndMerge(t *testing.T) {
	db, repo := integrityDB(t)
	ctx := context.Background()
	id, other := uuid.New(), uuid.New()
	_, err := db.Exec(`INSERT INTO users(id) VALUES($1),($2)`, id, other)
	require.NoError(t, err)
	p, err := repo.NotificationPreferences(ctx, id)
	require.NoError(t, err)
	require.False(t, p.Marketing)
	p.Marketing = true
	require.NoError(t, repo.SaveNotificationPreferences(ctx, id, p))
	allowed, err := repo.MarketingAllowed(ctx, id)
	require.NoError(t, err)
	require.True(t, allowed)
	current, err := repo.NotificationPreferences(ctx, id)
	require.NoError(t, err)
	require.EqualValues(t, 1, current.Revision)
	require.ErrorIs(t, repo.SaveNotificationPreferences(ctx, id, p), ErrNotificationConflict)
	current.Marketing = false
	require.NoError(t, repo.SaveNotificationPreferences(ctx, id, current))
	allowed, err = repo.MarketingAllowed(ctx, id)
	require.NoError(t, err)
	require.False(t, allowed)
	p.Marketing = true
	require.NoError(t, repo.SaveNotificationPreferences(ctx, other, p))
	_, err = db.Exec(`SELECT merge_customer_preferences($1,$2)`, id, other)
	require.NoError(t, err)
	allowed, err = repo.MarketingAllowed(ctx, id)
	require.NoError(t, err)
	require.False(t, allowed, "merging cannot override an opt-out")
	var events int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM notification_consent_events WHERE user_id=$1`, id).Scan(&events))
	require.Equal(t, 2, events)
}
func TestNotificationClickOwnershipAndConversion(t *testing.T) {
	db, repo := integrityDB(t)
	ctx := context.Background()
	id, other := uuid.New(), uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,expire_at,onboarding_completed) VALUES($1,NOW()+INTERVAL '2 hours',TRUE),($2,NULL,TRUE)`, id, other)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO payments(transaction_id,user_id,status,created_at) VALUES('old',$1,'fulfilled',NOW()-INTERVAL '10 days')`, id)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO payments(transaction_id,user_id,status,target_tariff) VALUES('recent-traffic',$1,'fulfilled','bypass:package')`, id)
	require.NoError(t, err)
	require.NoError(t, repo.QueueCustomerNotifications(ctx))
	n, err := repo.ClaimCustomerNotification(ctx)
	require.NoError(t, err)
	require.NotNil(t, n)
	require.Equal(t, "expiry_3h", n.Kind)
	require.NoError(t, repo.FinishCustomerNotification(ctx, n, "sent", "text", "", time.Now()))
	token := uuid.MustParse(n.Token)
	require.NoError(t, repo.RecordNotificationClick(ctx, other, token))
	var clicked bool
	require.NoError(t, db.QueryRow(`SELECT clicked_at IS NOT NULL FROM notification_outbox WHERE event_key=$1`, n.Key).Scan(&clicked))
	require.False(t, clicked)
	require.NoError(t, repo.RecordNotificationClick(ctx, id, token))
	require.NoError(t, repo.RecordNotificationClick(ctx, id, token))
	_, err = db.Exec(`INSERT INTO payments(transaction_id,user_id,status,target_tariff) VALUES('renewal',$1,'provisioning','month|3')`, id)
	require.NoError(t, err)
	require.NoError(t, repo.Payment.MarkFulfilled(ctx, "renewal"))
	require.NoError(t, repo.Payment.MarkFulfilled(ctx, "renewal"))
	m, err := repo.NotificationMetrics(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, m.Clicked)
	require.Equal(t, 1, m.Converted)
	history, err := repo.NotificationHistory(ctx, "", "", 1)
	require.NoError(t, err)
	require.Len(t, history, 2)
	purchase, err := repo.ClaimCustomerNotification(ctx)
	require.NoError(t, err)
	require.NotNil(t, purchase)
	require.Equal(t, "purchase_renewal", purchase.Kind)
	scenarios, err := repo.NotificationScenarios(ctx)
	require.NoError(t, err)
	require.Len(t, scenarios, 13)
	s := scenarios[0]
	s.Body = "Updated"
	require.NoError(t, repo.SaveNotificationScenario(ctx, s))
	require.ErrorIs(t, repo.SaveNotificationScenario(ctx, s), ErrNotificationConflict)
	for _, invalid := range []string{"{unknown}", "{unfinished"} {
		s.Body = invalid
		require.Error(t, s.Validate(), fmt.Sprint(invalid))
	}
}
