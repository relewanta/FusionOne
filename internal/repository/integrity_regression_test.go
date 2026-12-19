package repository

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func integrityDB(t *testing.T) (*sql.DB, *Repository) {
	t.Helper()
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set")
	}
	base, e := sql.Open("postgres", dsn)
	require.NoError(t, e)
	schema := "audit_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, e = base.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, e)
	t.Cleanup(func() { base.Exec("DROP SCHEMA " + schema + " CASCADE"); base.Close() })
	u, e := url.Parse(dsn)
	require.NoError(t, e)
	q := u.Query()
	q.Set("search_path", schema+",public")
	u.RawQuery = q.Encode()
	db, e := sql.Open("postgres", u.String())
	require.NoError(t, e)
	t.Cleanup(func() { db.Close() })
	files, e := filepath.Glob("../db/migrations/*.sql")
	require.NoError(t, e)
	require.NotEmpty(t, files)
	for _, p := range files {
		b, e := os.ReadFile(p)
		require.NoError(t, e)
		_, e = db.Exec(string(b))
		require.NoError(t, e, p)
	}
	return db, New(db)
}
func TestMergeRetainsTwoTicketHistories(t *testing.T) {
	db, repo := integrityDB(t)
	p, s := uuid.New(), uuid.New()
	_, e := db.Exec("INSERT INTO users(id,email,telegram_id) VALUES($1,'p@example.test',NULL),($2,NULL,12345)", p, s)
	require.NoError(t, e)
	_, e = db.Exec("INSERT INTO tickets(id,user_id,status) VALUES('p',$1,'open'),('s',$2,'open')", p, s)
	require.NoError(t, e)
	mailing, e := repo.Mailing.Create(context.Background(), "Hello", "text", "", "")
	require.NoError(t, e)
	require.NoError(t, repo.Mailing.RecordDelivery(context.Background(), mailing, s, true))
	e = repo.WithTx(context.Background(), func(r *Repository) error { return r.User.MergeAccounts(context.Background(), p, s) })
	require.NoError(t, e)
	var n int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM tickets WHERE user_id=$1", p).Scan(&n))
	require.Equal(t, 2, n)
	user, e := repo.User.GetByID(context.Background(), p)
	require.NoError(t, e)
	require.Equal(t, "p@example.test", user.Email.String)
	require.EqualValues(t, 12345, user.TelegramID.Int64)
	recorded, e := repo.Mailing.DeliveryRecorded(context.Background(), mailing, p)
	require.NoError(t, e)
	require.True(t, recorded)
}
func TestMergePreservesOldSubscriptionTokenAndSupportDelivery(t *testing.T) {
	db, repo := integrityDB(t)
	p, s := uuid.New(), uuid.New()
	token := strings.Repeat("a", 64)
	_, e := db.Exec("INSERT INTO users(id,email,telegram_id) VALUES($1,'p@example.test',NULL),($2,NULL,12345)", p, s)
	require.NoError(t, e)
	_, e = db.Exec("INSERT INTO combined_subscriptions(user_id,token) VALUES($1,$2)", s, token)
	require.NoError(t, e)
	_, e = db.Exec("INSERT INTO tickets(id,user_id,status) VALUES('s',$1,'closed')", s)
	require.NoError(t, e)
	var message int
	e = db.QueryRow("INSERT INTO ticket_messages(ticket_id,sender_type,sender_id,text) VALUES('s','admin','1','Test reply') RETURNING id").Scan(&message)
	require.NoError(t, e)
	_, e = db.Exec("INSERT INTO support_notifications(message_id,user_id) VALUES($1,$2)", message, s)
	require.NoError(t, e)
	e = repo.WithTx(context.Background(), func(r *Repository) error { return r.User.MergeAccounts(context.Background(), p, s) })
	require.NoError(t, e)
	var links, notifications, messages int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM combined_subscriptions WHERE token=$1", token).Scan(&links))
	require.NoError(t, db.QueryRow("SELECT count(*) FROM support_notifications WHERE message_id=$1", message).Scan(&notifications))
	require.NoError(t, db.QueryRow("SELECT count(*) FROM ticket_messages WHERE id=$1", message).Scan(&messages))
	require.Zero(t, links)
	require.Equal(t, 1, notifications)
	require.Equal(t, 1, messages)
	owner, err := repo.Bypass.SubscriptionOwner(context.Background(), token)
	require.NoError(t, err)
	require.Equal(t, p, owner)
}
func TestAutomationDuplicateCompletionIsNotSuccessfulClaim(t *testing.T) {
	db, repo := integrityDB(t)
	id := uuid.New()
	_, e := db.Exec("INSERT INTO users(id) VALUES($1)", id)
	require.NoError(t, e)
	rule := &AutomationRule{Name: "audit", ConditionType: "inactivity_days", ConditionValue: 1, ActionType: "add_days", ActionValue: 1, IsActive: true}
	require.NoError(t, repo.Automation.Create(context.Background(), rule))
	require.NoError(t, repo.QueueAutomation(context.Background(), rule.ID, id))
	require.NoError(t, repo.Automation.RecordExecution(context.Background(), rule.ID, id))
	require.ErrorIs(t, repo.Automation.RecordExecution(context.Background(), rule.ID, id), sql.ErrNoRows)
	var n int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM automation_executions WHERE rule_id=$1 AND user_id=$2", rule.ID, id).Scan(&n))
	require.Equal(t, 1, n)
}
func TestPaymentOutboxAndRevokedSessionsAreDurable(t *testing.T) {
	db, repo := integrityDB(t)
	ctx := context.Background()
	id := uuid.New()
	_, e := db.Exec("INSERT INTO users(id) VALUES($1)", id)
	require.NoError(t, e)
	require.NoError(t, repo.CreateDevicePayment(ctx, "test-order", id, 199, "test"))
	_, e = db.Exec("UPDATE payments SET status='paid' WHERE transaction_id='test-order'")
	require.NoError(t, e)
	require.NoError(t, repo.Payment.MarkFulfilled(ctx, "test-order"))
	require.NoError(t, repo.Payment.MarkFulfilled(ctx, "test-order"))
	var n int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM notification_outbox WHERE event_key='payment:test-order'").Scan(&n))
	require.Equal(t, 1, n)
	notification, e := repo.ClaimCustomerNotification(ctx)
	require.NoError(t, e)
	require.NotNil(t, notification)
	duplicate, e := repo.ClaimCustomerNotification(ctx)
	require.NoError(t, e)
	require.Nil(t, duplicate)
	require.NoError(t, repo.FinishCustomerNotification(ctx, notification, "sent", "confirmed", "", time.Now()))
	duplicate, e = repo.ClaimCustomerNotification(ctx)
	require.NoError(t, e)
	require.Nil(t, duplicate)
	require.NoError(t, repo.RevokeSession(ctx, "secret-token", time.Now().Add(time.Hour)))
	revoked, e := repo.SessionRevoked(ctx, "secret-token", "user", id.String(), time.Now())
	require.NoError(t, e)
	require.True(t, revoked)
	revoked, e = repo.SessionRevoked(ctx, "different-token", "user", id.String(), time.Now())
	require.NoError(t, e)
	require.False(t, revoked)
	require.NoError(t, repo.RevokeAllSessions(ctx, "user", id.String()))
	revoked, e = repo.SessionRevoked(ctx, "different-token", "user", id.String(), time.Now().Add(-time.Hour))
	require.NoError(t, e)
	require.True(t, revoked)
}

func TestStaleExpiryRollbackCannotEraseNewPurchase(t *testing.T) {
	db, repo := integrityDB(t)
	ctx := context.Background()
	id := uuid.New()
	expected := time.Now().UTC().Truncate(time.Second)
	newer := expected.Add(24 * time.Hour)
	_, e := db.Exec("INSERT INTO users(id,expire_at) VALUES($1,$2)", id, newer)
	require.NoError(t, e)
	require.Error(t, repo.RestoreExpiry(ctx, id, sql.NullTime{}, expected))
	user, e := repo.User.GetByID(ctx, id)
	require.NoError(t, e)
	require.True(t, newer.Equal(user.ExpireAt.Time))
}

func TestConsentDurablyQueuesOneTrialAndStoresDocumentVersion(t *testing.T) {
	db, repo := integrityDB(t)
	ctx := context.Background()
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id) VALUES($1)`, id)
	require.NoError(t, err)
	version := LegalVersion("https://example.test/terms/v1", "", "https://example.test/privacy/v1", "1")
	for i := 0; i < 2; i++ {
		require.NoError(t, repo.RecordLegalAcceptance(ctx, id, version, "miniapp", map[string]string{"terms": "https://example.test/terms/v1"}, 3, 3, 0))
	}
	var accepted bool
	var storedVersion string
	require.NoError(t, db.QueryRow(`SELECT agreements_accepted,agreements_version FROM users WHERE id=$1`, id).Scan(&accepted, &storedVersion))
	require.True(t, accepted)
	require.Equal(t, version, storedVersion)
	pending, err := repo.HasPendingTrial(ctx, id)
	require.NoError(t, err)
	require.True(t, pending)
	owner, days, err := repo.ClaimInitialBenefit(ctx)
	require.NoError(t, err)
	require.Equal(t, id, owner)
	require.Equal(t, 3, days)
	another, _, err := repo.ClaimInitialBenefit(ctx)
	require.NoError(t, err)
	require.Equal(t, uuid.Nil, another)
	require.NoError(t, repo.FinishInitialBenefit(ctx, id))
	pending, err = repo.HasPendingTrial(ctx, id)
	require.NoError(t, err)
	require.False(t, pending)
}
