package v1candidate

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
)

type offlineOrderFixtureAuthority struct {
	epoch string
	deny  bool
}

func (a *offlineOrderFixtureAuthority) VerifyRecoveredOrder(_ context.Context, _ *sql.Tx, epoch string, envelope recovery.Envelope, c recovery.ServerContext, _ time.Time) error {
	// Explicit local independently configured owner/capsule fixture, not custody proof.
	if a.deny || epoch != a.epoch || c.OwnerID != userA || c.Mapping.UserID != userA || c.Mapping.VerifiedEmail != "owner@example.test" || envelope.Binding().OrderID != c.OrderID {
		return ErrOfflineOrderRecovery
	}
	return nil
}

type offlineOrderFixture struct {
	intent    recovery.Envelope
	db        *sql.DB
	store     *OfflineOrderRecovery
	authority *offlineOrderFixtureAuthority
	epoch     string
	key       *rsa.PrivateKey
	envelope  recovery.Envelope
	proof     payment.ExactStatus
	c         recovery.ServerContext
}

func newOfflineOrderFixture(t *testing.T) offlineOrderFixture {
	t.Helper()
	_, money, provider, command, _, now, _ := moneyFixture(t)
	a, err := money.journal.Read(t.Context(), command.ID, command.OwnerID)
	require.NoError(t, err)
	c := a.Prepared.UnverifiedServerContext()
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	require.NoError(t, err)
	sealer, err := recovery.NewSealer(&key.PublicKey, []byte("01234567890123456789012345678901"))
	require.NoError(t, err)
	raw, err := json.Marshal(c)
	require.NoError(t, err)
	envelope, err := sealer.Seal(recovery.Binding{OrderID: c.OrderID, Stage: "prepared"}, raw)
	require.NoError(t, err)
	intentRaw, err := json.Marshal(map[string]any{"version": 1, "order_id": c.OrderID, "attempt_id": command.ID, "provider": command.Provider, "merchant": command.Merchant, "prepared_logical": envelope.LogicalHash(), "prepared_cipher": envelope.CipherHash(), "created_at": a.CreatedAt})
	require.NoError(t, err)
	intent, err := sealer.Seal(recovery.Binding{OrderID: c.OrderID, AttemptID: command.ID, Stage: "create_intent"}, intentRaw)
	require.NoError(t, err)
	db, _ := catalogDB(t)
	exec(t, db, `INSERT INTO users(id,verified_email,access_state,disabled_reason,revision) VALUES($1,'owner@example.test','banned','fixture_replayed_restriction',7)`, userA)
	sales, err := NewSalesStore(db, func() time.Time { return *now }, nil)
	require.NoError(t, err)
	epoch, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	authority := &offlineOrderFixtureAuthority{epoch: epoch}
	store, err := NewOfflineOrderRecovery(db, authority, func() time.Time { return *now })
	require.NoError(t, err)
	return offlineOrderFixture{intent, db, store, authority, epoch, key, envelope, verifiedMoney(t, money, provider, command), c}
}

func (f offlineOrderFixture) checkClosed(t *testing.T, orders int) {
	t.Helper()
	var n, events, jobs, rights, closed int
	var held bool
	var state string
	var revision int64
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM orders`).Scan(&n))
	require.Equal(t, orders, n)
	events, jobs, rights = moneyCounts(t, f.db)
	require.Zero(t, events)
	require.Zero(t, jobs)
	require.Zero(t, rights)
	require.NoError(t, f.db.QueryRow(`SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&held))
	require.True(t, held)
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='recovery_hold'`).Scan(&closed))
	require.Equal(t, 4, closed)
	require.NoError(t, f.db.QueryRow(`SELECT access_state,revision FROM users WHERE id=$1`, userA).Scan(&state, &revision))
	require.Equal(t, "banned", state)
	require.EqualValues(t, 7, revision)
}

func TestOfflineOrderRecoverySQLExactCapsuleConcurrentReplayNoRights(t *testing.T) {
	f := newOfflineOrderFixture(t)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	duplicates := make(chan bool, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			replay, err := f.store.Import(t.Context(), f.epoch, userA, f.envelope, f.intent, f.key, f.proof)
			errs <- err
			duplicates <- replay
		}()
	}
	wg.Wait()
	close(errs)
	close(duplicates)
	for err := range errs {
		require.NoError(t, err)
	}
	var replayed int
	for replay := range duplicates {
		if replay {
			replayed++
		}
	}
	require.Equal(t, 3, replayed)
	f.checkClosed(t, 1)
	var status, actions string
	var audits int
	require.NoError(t, f.db.QueryRow(`SELECT status,array_to_string(allowed_actions,',') FROM orders`).Scan(&status, &actions))
	require.Equal(t, "resolution_required", status)
	require.Equal(t, "view,resolve", actions)
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='offline_order_recovered'`).Scan(&audits))
	require.Equal(t, 1, audits)
	d, err := readDraft(f.db.QueryRow(draftSelect+` WHERE id=$1`, f.c.OrderID))
	require.NoError(t, err)
	require.Equal(t, f.c.SnapshotHash, d.Quote.Hash())
	require.Equal(t, f.c.AmountMinor, d.Quote.Snapshot().AmountMinor)
	require.Equal(t, f.c.AccountRevision, d.AccountRevision)
}

func TestOfflineOrderRecoverySQLRejectsUntrustedBindingsAndPartialCommit(t *testing.T) {
	f := newOfflineOrderFixture(t)
	t.Run("authority_required", func(t *testing.T) {
		_, err := NewOfflineOrderRecovery(f.db, nil, time.Now)
		require.Error(t, err)
		var missing *offlineOrderFixtureAuthority
		_, err = NewOfflineOrderRecovery(f.db, missing, time.Now)
		require.Error(t, err)
		f.authority.deny = true
		_, err = f.store.Import(t.Context(), f.epoch, userA, f.envelope, f.intent, f.key, f.proof)
		require.Error(t, err)
		f.authority.deny = false
	})
	for _, tc := range []struct {
		name, epoch, owner string
		proof              payment.ExactStatus
	}{
		{"wrong_epoch", id(79201), userA, f.proof}, {"wrong_owner", f.epoch, userB, f.proof}, {"unverified_provider", f.epoch, userA, payment.ExactStatus{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.store.Import(t.Context(), tc.epoch, tc.owner, f.envelope, f.intent, f.key, tc.proof)
			require.Error(t, err)
			f.checkClosed(t, 0)
		})
	}
	t.Run("modified_capsule", func(t *testing.T) {
		var wire map[string]any
		require.NoError(t, json.Unmarshal(f.envelope.Bytes(), &wire))
		wire["order_id"] = id(79202)
		raw, err := json.Marshal(wire)
		require.NoError(t, err)
		changed, err := recovery.DecodeEnvelope(raw)
		require.NoError(t, err)
		_, err = f.store.Import(t.Context(), f.epoch, userA, changed, f.intent, f.key, f.proof)
		require.Error(t, err)
	})
	t.Run("audit_rollback", func(t *testing.T) {
		exec(t, f.db, `CREATE FUNCTION fail_offline_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='offline_order_recovered' THEN RAISE EXCEPTION 'fixture_audit_failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER fail_offline_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_offline_audit()`)
		_, err := f.store.Import(t.Context(), f.epoch, userA, f.envelope, f.intent, f.key, f.proof)
		require.Error(t, err)
		f.checkClosed(t, 0)
		exec(t, f.db, `DROP TRIGGER fail_offline_audit ON admin_audit`)
	})
	_, err := f.store.Import(t.Context(), f.epoch, userA, f.envelope, f.intent, f.key, f.proof)
	require.NoError(t, err)
	f.checkClosed(t, 1)
	t.Run("completed_barrier_and_stale_epoch", func(t *testing.T) {
		exec(t, f.db, `UPDATE security_recovery_state SET restore_completed_at=clock_timestamp() WHERE singleton`)
		_, err := f.store.Import(t.Context(), f.epoch, userA, f.envelope, f.intent, f.key, f.proof)
		require.ErrorIs(t, err, ErrOfflineOrderRecovery)
	})
}
