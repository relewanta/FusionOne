package v1candidate

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"remnawave-fusion/internal/recovery"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/orderdraft"
)

func draftFixture(t *testing.T) (*sql.DB, *CatalogReader, *DraftStore, DraftCommand, *time.Time) {
	t.Helper()
	db, catalog := catalogDB(t)
	exec(t, db, `INSERT INTO users(id,verified_email,access_state,revision) VALUES($1,'owner@example.test','enabled',1),($2,'other@example.test','enabled',1)`, userA, userB)
	now := time.Date(2028, 2, 29, 23, 59, 59, 0, time.UTC)
	store, err := NewDraftStore(context.Background(), db, DraftPolicy{TTL: 2 * time.Second, DataPolicyRef: "fixture-only-no-production-approval", Limits: orderdraft.Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 10, PSPMaximumMinor: 100000, DeviceEvidenceRef: "synthetic-device-capability", PSPEvidenceRef: "synthetic-merchant-capability"}}, func() time.Time { return now })
	require.NoError(t, err)
	terms, err := catalog.Select(context.Background(), id(2))
	require.NoError(t, err)
	seedSafeInboundFixture(t, db, terms.Snapshot().PolicyHash, now)
	return db, catalog, store, DraftCommand{ID: id(20), OwnerID: userA, OfferID: id(2), SelectedTermsHash: terms.Hash(), Channel: "web", Devices: 4}, &now
}
func TestDraftSQLFrozenReplayAndNewSelection(t *testing.T) {
	db, catalog, store, command, _ := draftFixture(t)
	ctx := context.Background()
	first, err := store.CreateOrdinary(ctx, command)
	require.NoError(t, err)
	require.Equal(t, int64(204), first.Quote.Snapshot().AmountMinor)
	// Same price, different duration/rate basis/squad set: this is a NEW selection.
	exec(t, db, `UPDATE tariffs SET duration_days=2,revision=2,extra_seat_rate='{"rate_minor":103,"basis_seconds":172800,"psp_minimum_minor":1,"rounding_policy":"half_up"}' WHERE id=$1`, id(2))
	exec(t, db, `UPDATE product_policy SET revision=2,ordinary_policy='{"squad_uuids":["40000000-0000-4000-8000-000000000002"]}'`)
	replay, err := store.CreateOrdinary(ctx, command)
	require.NoError(t, err)
	require.Equal(t, first.Quote.Hash(), replay.Quote.Hash())
	terms, err := catalog.Select(ctx, id(2))
	require.NoError(t, err)
	changed := command
	changed.SelectedTermsHash = terms.Hash()
	_, err = store.CreateOrdinary(ctx, changed)
	require.ErrorIs(t, err, orderdraft.ErrSelectionChanged)
	changed.ID = id(21)
	_, err = store.CreateOrdinary(ctx, changed)
	require.ErrorIs(t, err, ErrInboundUnsafe, "new routing policy requires its own verified membership")
	seedSafeInboundFixture(t, db, terms.Snapshot().PolicyHash, store.now())
	second, err := store.CreateOrdinary(ctx, changed)
	require.NoError(t, err)
	require.Equal(t, first.Quote.Snapshot().AmountMinor, second.Quote.Snapshot().AmountMinor)
	require.NotEqual(t, first.ID, second.ID)
	require.NotEqual(t, first.Quote.Hash(), second.Quote.Hash())
	stale := command
	stale.ID = id(22)
	_, err = store.CreateOrdinary(ctx, stale)
	require.ErrorIs(t, err, orderdraft.ErrSelectionChanged)
	exec(t, db, `DELETE FROM tariffs WHERE id=$1`, id(2))
	saved, err := store.Read(ctx, first.ID, userA)
	require.NoError(t, err)
	require.Equal(t, first.Quote.Hash(), saved.Quote.Hash())
	prepared, err := store.PreparedForNewAttempt(ctx, first.ID, userA)
	require.NoError(t, err)
	context := prepared.UnverifiedServerContext()
	require.Equal(t, "owner@example.test", context.Mapping.VerifiedEmail)
	require.Equal(t, first.Quote.Hash(), context.SnapshotHash)
	require.Equal(t, int64(204), context.AmountMinor)
	reject(t, db, `UPDATE orders SET snapshot_hash=repeat('0',64) WHERE id=$1`, first.ID)
	reject(t, db, `UPDATE orders SET valid_until=valid_until+interval '1 day' WHERE id=$1`, first.ID)
	var attempts, events int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM payment_attempts),(SELECT count(*) FROM financial_events)`).Scan(&attempts, &events))
	require.Zero(t, attempts)
	require.Zero(t, events)
}

func TestDraftSQLConcurrentEquivalentSelectionsReuseOneOrder(t *testing.T) {
	db, _, store, command, _ := draftFixture(t)
	first, err := store.CreateOrdinary(context.Background(), command)
	require.NoError(t, err)
	command.ID = id(21)
	second, err := store.CreateOrdinary(context.Background(), command)
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM orders WHERE user_id=$1`, command.OwnerID).Scan(&count))
	require.Equal(t, 1, count)
}

func TestDraftSQLOwnerExpiryAndAccountRevision(t *testing.T) {
	db, _, store, c, now := draftFixture(t)
	ctx := context.Background()
	d, err := store.CreateOrdinary(ctx, c)
	require.NoError(t, err)
	_, err = store.Read(ctx, c.ID, userB)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
	_, err = store.PreparedForNewAttempt(ctx, c.ID, userB)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
	other := c
	other.OwnerID = userB
	_, err = store.CreateOrdinary(ctx, other)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
	*now = d.ValidUntil.Add(-time.Microsecond)
	_, err = store.PreparedForNewAttempt(ctx, c.ID, userA)
	require.NoError(t, err)
	*now = d.ValidUntil
	_, err = store.PreparedForNewAttempt(ctx, c.ID, userA)
	require.ErrorIs(t, err, orderdraft.ErrExpired)
	*now = d.CreatedAt
	exec(t, db, `UPDATE users SET revision=revision+1 WHERE id=$1`, userA)
	_, err = store.PreparedForNewAttempt(ctx, c.ID, userA)
	require.ErrorIs(t, err, orderdraft.ErrAccountChanged)
	c.ID = id(21)
	_, err = store.CreateOrdinary(ctx, c)
	require.NoError(t, err)
	exec(t, db, `UPDATE users SET verified_email=NULL,telegram_id=NULL WHERE id=$1`, userA)
	_, err = store.PreparedForNewAttempt(ctx, c.ID, userA)
	require.Error(t, err, "no guessed identity mapping")
	exec(t, db, `UPDATE users SET access_state='banned',disabled_reason='fixture' WHERE id=$1`, userA)
	_, err = store.PreparedForNewAttempt(ctx, c.ID, userA)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
	c.ID = id(22)
	_, err = store.CreateOrdinary(ctx, c)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
}
func TestDraftSQLConcurrentReplayIsSingleImmutableOrder(t *testing.T) {
	db, _, store, c, _ := draftFixture(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	results := make(chan Draft, 4)
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); d, e := store.CreateOrdinary(ctx, c); results <- d; errs <- e }()
	}
	wg.Wait()
	close(results)
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	hash := ""
	for d := range results {
		if hash == "" {
			hash = d.Quote.Hash()
		}
		require.Equal(t, hash, d.Quote.Hash())
	}
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM orders WHERE id=$1`, c.ID).Scan(&count))
	require.Equal(t, 1, count)
	// Observe PostgreSQL's actual row-lock wait, not only goroutine scheduling.
	holder, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer holder.Rollback()
	_, err = holder.Exec(`SELECT id FROM users WHERE id=$1 FOR UPDATE`, userA)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { _, err := store.CreateOrdinary(ctx, c); done <- err }()
	require.Eventually(t, func() bool {
		var blocked bool
		e := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'SELECT revision,access_state%')`).Scan(&blocked)
		return e == nil && blocked
	}, 3*time.Second, 5*time.Millisecond)
	require.NoError(t, holder.Commit())
	require.NoError(t, <-done)
}

// Only the newly created disposable database from catalogDB is destroyed.
// This is LOCAL encrypted recovery proof, not an off-host/merchant/DR gate.
func TestDraftSQLRecoveryAfterLocalDatabaseLoss(t *testing.T) {
	db, _, store, c, _ := draftFixture(t)
	ctx := context.Background()
	draft, err := store.CreateOrdinary(ctx, c)
	require.NoError(t, err)
	prepared, err := store.PreparedForNewAttempt(ctx, c.ID, userA)
	require.NoError(t, err)
	raw, err := json.Marshal(prepared.UnverifiedServerContext())
	require.NoError(t, err)
	private, err := rsa.GenerateKey(rand.Reader, 3072)
	require.NoError(t, err)
	index := make([]byte, 32)
	_, err = rand.Read(index)
	require.NoError(t, err)
	sealer, err := recovery.NewSealer(&private.PublicKey, index)
	require.NoError(t, err)
	envelope, err := sealer.Seal(recovery.Binding{OrderID: c.ID, Stage: "prepared"}, raw)
	require.NoError(t, err)
	dir := filepath.Join(t.TempDir(), "recovery")
	vault, err := recovery.NewLocalStore(dir)
	require.NoError(t, err)
	defer vault.Close()
	_, err = vault.PutIfAbsent(ctx, envelope)
	require.NoError(t, err)
	// Remove the ONLY source database tables; no current catalog or owner mapping
	// can now be used to guess historical terms. No external databases are used.
	exec(t, db, `DROP SCHEMA public CASCADE`)
	require.Error(t, db.QueryRow(`SELECT snapshot FROM orders LIMIT 1`).Scan(new(string)))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	sealed, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	require.NoError(t, err)
	require.NotContains(t, string(sealed), "owner@example.test")
	recoveredEnvelope, err := recovery.DecodeEnvelope(sealed)
	require.NoError(t, err)
	plain, err := recovery.OpenUnverified(private, recoveredEnvelope)
	require.NoError(t, err)
	// Independent expected owner is fixture identity, never asserted by capsule.
	restored, err := recovery.DecodePreparedUnverified(recoveredEnvelope, plain, userA, orderdraft.VerifyRecoverySnapshot)
	require.NoError(t, err)
	v := restored.UnverifiedServerContext()
	require.Equal(t, draft.Quote.Hash(), v.SnapshotHash)
	require.Equal(t, "owner@example.test", v.Mapping.VerifiedEmail)
	require.Equal(t, draft.OwnerID, v.OwnerID)
	require.Equal(t, draft.ID, v.OrderID)
	require.Equal(t, int64(204), v.AmountMinor)
	_, err = recovery.DecodePreparedUnverified(recoveredEnvelope, plain, userB, orderdraft.VerifyRecoverySnapshot)
	require.Error(t, err)
}
