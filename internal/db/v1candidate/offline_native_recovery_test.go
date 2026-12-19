package v1candidate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/recovery"
)

// The controller accepts only catalog_<uuid> fixture DBs on its owned PG. All
// dumps remain in the PG tmpfs; no host Docker volumes or application ingress.
func offlineNativePhase(t *testing.T, phase, database string) string {
	t.Helper()
	require.Equal(t, "owned-disposable", os.Getenv("FUSION_P164_NATIVE_DUMP"))
	raw, err := json.Marshal(map[string]string{"phase": phase, "database": database})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile("/tmp/p164-request.json", raw, 0600))
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		raw, err = os.ReadFile("/tmp/p164-" + phase + ".ack")
		if err == nil {
			return strings.TrimSpace(string(raw))
		}
		require.True(t, os.IsNotExist(err))
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("native recovery controller deadline")
		}
	}
}

func TestOfflineNativeRecoverySQLLostOrderPaidRefundAndRestrictions(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("owned native PostgreSQL required")
	}
	old, _ := catalogDB(t)
	exec(t, old, `INSERT INTO users(id,verified_email,access_state,revision) VALUES($1,'owner@example.test','enabled',1)`, userA)
	now := time.Date(2028, 3, 1, 0, 1, 0, 0, time.UTC)
	sales, err := NewSalesStore(old, func() time.Time { return now }, nil)
	require.NoError(t, err)
	oldEpoch, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	// Explicit PRE-disaster fixture healthy baseline, never a recovery release API.
	exec(t, old, `UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1 WHERE singleton`, now.Add(-time.Minute))
	skew := time.Second
	oldReader, err := NewRestoreSessionReader(old, &skew)
	require.NoError(t, err)
	p, err := oldReader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	token, err := p.IssueUser("same-fixture-signing-key-at-least-32-bytes", uuid.MustParse(userA), "", now, time.Hour)
	require.NoError(t, err)
	var database string
	require.NoError(t, old.QueryRow(`SELECT current_database()`).Scan(&database))
	require.Equal(t, "snapshot-saved", offlineNativePhase(t, "snapshot", database))
	// The source payment/capsules are created AFTER the real snapshot. Only the
	// separate local merchant simulator survives, never a real provider request.
	f := newOfflineOrderFixture(t)
	// Seed the exact frozen source order into the original owned DB, then use
	// the actual money writer before losing that post-snapshot state. Fixture
	// seeding supplies no new price or provider authority.
	c := f.c
	contextRaw, err := json.Marshal(c)
	require.NoError(t, err)
	intentPlain, err := recovery.OpenUnverified(f.key, f.intent)
	require.NoError(t, err)
	attempt, err := recovery.DecodeCreateIntentUnverified(f.envelope, f.intent, intentPlain)
	require.NoError(t, err)
	clear(intentPlain)
	_, merchantSource, externalSource, err := f.proof.Values()
	require.NoError(t, err)
	exec(t, old, `INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,created_at) VALUES($1,$2,$3,1,$4,$5,$6,$7,$8,$9,'web','pending',$10)`, c.OrderID, c.OwnerID, c.Kind, string(c.Snapshot), c.SnapshotHash, c.AmountMinor, c.Currency, c.ValidUntil, c.AccountRevision, c.CreatedAt)
	exec(t, old, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state,created_at,recovery_context) VALUES($1,$2,$3,'platega',$4,$5,'pending',$6,$7)`, attempt.ID, c.OrderID, c.OwnerID, merchantSource, externalSource, attempt.CreatedAt, string(contextRaw))
	sourceDrafts, err := NewDraftStore(t.Context(), old, DraftPolicy{TTL: time.Minute, DataPolicyRef: c.DataPolicyRef}, func() time.Time { return now })
	require.NoError(t, err)
	sourceJournal, err := NewAttemptJournal(sourceDrafts)
	require.NoError(t, err)
	sourceMoney, err := NewMoneyStore(sourceJournal)
	require.NoError(t, err)
	_, err = sourceMoney.RecordVerified(t.Context(), f.proof, ServerPaidTime{Provider: "platega", Merchant: merchantSource, Transaction: externalSource, Reference: "fixture_verified_provider_paid_time", PaidAt: c.CreatedAt.Add(time.Second), Known: true})
	require.NoError(t, err)
	sourceEvents, _, _ := moneyCounts(t, old)
	require.Equal(t, 1, sourceEvents)
	exec(t, old, `UPDATE users SET access_state='banned',disabled_reason='post_snapshot_ban',revision=7 WHERE id=$1`, userA)
	restoredName := offlineNativePhase(t, "restore", database)
	require.Equal(t, database+"_p164", restoredName)
	u, err := url.Parse(catalogDSN)
	require.NoError(t, err)
	u.Path = "/" + restoredName
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var count int
	var restoredState string
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM orders`).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, db.QueryRow(`SELECT access_state FROM users WHERE id=$1`, userA).Scan(&restoredState))
	require.Equal(t, "enabled", restoredState)
	sales, err = NewSalesStore(db, func() time.Time { return now }, nil)
	require.NoError(t, err)
	epoch, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	require.NotEqual(t, oldEpoch, epoch)
	reader, err := NewRestoreSessionReader(db, &skew)
	require.NoError(t, err)
	p, err = reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	_, err = p.ValidateUser(token, "same-fixture-signing-key-at-least-32-bytes", now)
	require.Error(t, err)
	// Independently generated fixture trust root signs the exact current epoch
	// and restrictive baseline. This is local custody simulation only.
	intent := recovery.SecurityIntent{Version: 1, OperationID: id(79301), Kind: "ban", SubjectKind: "user", SubjectID: userA, Revision: 7, Actor: "offline-fixture-owner", Reason: "post_snapshot_ban", CreatedAt: now.Add(-time.Second)}
	raw, err := json.Marshal(intent)
	require.NoError(t, err)
	sealer, err := recovery.NewSealer(&f.key.PublicKey, []byte("01234567890123456789012345678901"))
	require.NoError(t, err)
	sealed, err := sealer.Seal(recovery.Binding{OrderID: intent.OperationID, Stage: "security_intent"}, raw)
	require.NoError(t, err)
	objects := []recovery.SecurityObject{{OperationID: intent.OperationID, CipherHash: sealed.CipherHash()}}
	hash, err := recovery.SecurityInventoryHash(objects)
	require.NoError(t, err)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	review := recovery.SecurityOwnerReview{Version: 1, Epoch: epoch, InventoryHash: hash, CustodyRef: "local_owned_fixture_only", ReviewedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute)}
	message, err := review.SigningBytes()
	require.NoError(t, err)
	raw, err = json.Marshal(review)
	require.NoError(t, err)
	owner, err := recovery.NewOfflineSecurityOwner(public, raw, ed25519.Sign(private, message), func() time.Time { return now })
	require.NoError(t, err)
	require.NoError(t, recovery.ReplaySecurity(t.Context(), epoch, objects, []recovery.Envelope{sealed}, f.key, owner, nativeCanonicalSink{reader}))
	f.authority.epoch = epoch
	store, err := NewOfflineOrderRecovery(db, f.authority, func() time.Time { return now })
	require.NoError(t, err)
	_, err = store.Import(t.Context(), epoch, userA, f.envelope, f.intent, f.key, f.proof)
	require.NoError(t, err)
	// No runtime deployment, policy release, grant or native write occurs. Offline
	// factual recovery follows security replay while hold remains active.
	drafts, err := NewDraftStore(t.Context(), db, DraftPolicy{TTL: time.Minute, DataPolicyRef: f.c.DataPolicyRef}, func() time.Time { return now })
	require.NoError(t, err)
	journal, err := NewAttemptJournal(drafts)
	require.NoError(t, err)
	money, err := NewMoneyStore(journal)
	require.NoError(t, err)
	exact, merchant, external, err := f.proof.Values()
	require.NoError(t, err)
	timing := ServerPaidTime{Provider: "platega", Merchant: merchant, Transaction: external, Reference: "fixture_verified_provider_paid_time", PaidAt: f.c.CreatedAt.Add(time.Second), Known: true}
	_, err = money.RecordVerified(t.Context(), f.proof, ServerPaidTime{})
	require.NoError(t, err)
	for range 3 {
		result, err := money.RecordVerified(t.Context(), f.proof, timing)
		require.NoError(t, err)
		require.Equal(t, "resolution_required", result.JobState)
	}
	command := AttemptCommand{ID: exact.AttemptID, OrderID: exact.OrderID, OwnerID: exact.OwnerID, Provider: "platega", Merchant: merchant, SnapshotHash: exact.SnapshotHash}
	authority := &refundAuthorityFixture{now: now.Add(-time.Second), amount: 100, external: "fixture_post_snapshot_refund", confirmed: true}
	refunds, err := NewRefundStore(journal, authority)
	require.NoError(t, err)
	request := RefundRequestCommand{ID: id(79302), Reason: "offline_provider_recovery", Reference: "fixture_refund_request", Attempt: command, AmountMinor: 100}
	operator := salesOwner(now)
	_, err = refunds.Request(operator, request)
	require.NoError(t, err)
	for range 3 {
		_, err = refunds.Confirm(operator, refundCommand(request, 79303))
		require.NoError(t, err)
	}
	var paid, refunded int64
	var events, jobs, rights int
	events, jobs, rights = moneyCounts(t, db)
	require.Equal(t, 2, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
	require.NoError(t, db.QueryRow(`SELECT COALESCE(sum(amount_minor) FILTER(WHERE kind='paid'),0),COALESCE(sum(amount_minor) FILTER(WHERE kind='refund'),0) FROM financial_events`).Scan(&paid, &refunded))
	require.Equal(t, f.c.AmountMinor, paid)
	require.EqualValues(t, 100, refunded)
	var rev int64
	var held bool
	require.NoError(t, db.QueryRow(`SELECT access_state,revision FROM users WHERE id=$1`, userA).Scan(&restoredState, &rev))
	require.Equal(t, "banned", restoredState)
	require.EqualValues(t, 7, rev)
	require.NoError(t, db.QueryRow(`SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&held))
	require.True(t, held)
	// Reconstructed stores see durable work, but cannot invent a fulfilled right.
	restarted, err := NewMoneyStore(journal)
	require.NoError(t, err)
	result, err := restarted.RecordVerified(t.Context(), f.proof, timing)
	require.NoError(t, err)
	require.True(t, result.Duplicate)
	t.Logf("native old snapshot→post-snapshot encrypted order→fresh epoch/restrictive replay→paid=%d/refund=%d; events2/jobs1/rights0; hold retained; native Panel/traffic remains separate", paid, refunded)
}

type nativeCanonicalSink struct{ reader *RestoreSessionReader }

func (s nativeCanonicalSink) HoldSecurityRecovery(ctx context.Context, epoch string) error {
	return s.reader.HoldSecurityRecovery(ctx, epoch)
}
func (s nativeCanonicalSink) ApplyRestriction(ctx context.Context, epoch string, intent recovery.SecurityIntent) error {
	return s.reader.ReplayRestriction(ctx, epoch, intent)
}
