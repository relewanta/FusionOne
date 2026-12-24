package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/recovery"
)

func attemptFixtureSQL(t *testing.T) (*sql.DB, *DraftStore, *AttemptJournal, AttemptCommand, *time.Time) {
	t.Helper()
	db, _, drafts, c, now := draftFixture(t)
	d, err := drafts.CreateOrdinary(context.Background(), c)
	require.NoError(t, err)
	seedOpenSalesFixture(t, db)
	j, err := NewAttemptJournal(drafts)
	require.NoError(t, err)
	return db, drafts, j, AttemptCommand{ID: id(30), OrderID: d.ID, OwnerID: d.OwnerID, Provider: "fixture-provider", Merchant: "fixture-merchant", SnapshotHash: d.Quote.Hash()}, now
}
func noChargeFixture(a AttemptRecord) NoChargeFact {
	v := a.Prepared.UnverifiedServerContext()
	return NoChargeFact{Provider: a.Provider, Merchant: a.Merchant, OrderID: a.OrderID, OwnerID: a.OwnerID, AttemptID: a.ID, SnapshotHash: a.SnapshotHash, AmountMinor: v.AmountMinor, Currency: v.Currency, Reference: "fixture_no_charge_1", Origin: "verified_create_rejection", Confirmed: true}
}
func invoiceAttemptFixture(a AttemptRecord) recovery.Invoice {
	v := a.Prepared.UnverifiedServerContext()
	return recovery.Invoice{Provider: a.Provider, Merchant: a.Merchant, OrderID: a.OrderID, OwnerID: a.OwnerID, SnapshotHash: a.SnapshotHash, AmountMinor: v.AmountMinor, Currency: v.Currency, ExternalTx: "fixture_tx_1", PayURL: "https://pay.example.test/fixture"}
}
func TestAttemptNoChargeFactRequiresCompleteBinding(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/t019-catalog.json")
	require.NoError(t, err)
	var fixture struct {
		Policy catalog.ServerPolicy  `json:"policy"`
		Offers []catalog.ServerOffer `json:"offers"`
	}
	require.NoError(t, json.Unmarshal(raw, &fixture))
	p, err := catalog.NewPolicy(fixture.Policy)
	require.NoError(t, err)
	o, err := catalog.NewOffer(p, fixture.Offers[0])
	require.NoError(t, err)
	terms, err := o.Select()
	require.NoError(t, err)
	q, err := orderdraft.Ordinary(terms, 4, orderdraft.Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 10, PSPMaximumMinor: 100000, DeviceEvidenceRef: "fixture", PSPEvidenceRef: "fixture"})
	require.NoError(t, err)
	prepared, err := recovery.NewPreparedFromServer(userA, recovery.ServerContext{Version: 1, OrderID: id(20), OwnerID: userA, Kind: "ordinary_period", AccountRevision: 1, Quantity: 1, AmountMinor: q.Snapshot().AmountMinor, Currency: "RUB", SnapshotVersion: 1, SnapshotHash: q.Hash(), Snapshot: q.Bytes(), Mapping: recovery.Mapping{UserID: userA, TelegramID: 123456}, CreatedAt: time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC), ValidUntil: time.Date(2028, 2, 29, 0, 1, 0, 0, time.UTC), DataPolicyRef: "fixture-no-production-approval"}, orderdraft.VerifyRecoverySnapshot)
	require.NoError(t, err)
	a := AttemptRecord{AttemptCommand: AttemptCommand{ID: id(30), OrderID: id(20), OwnerID: userA, Provider: "fixture-provider", Merchant: "fixture-merchant", SnapshotHash: q.Hash()}, Prepared: prepared}
	proof := noChargeFixture(a)
	require.True(t, factMatches(a, proof))
	changes := map[string]func(*NoChargeFact){"http400_only": func(f *NoChargeFact) { f.Origin = "HTTP400" }, "unconfirmed": func(f *NoChargeFact) { f.Confirmed = false }, "no_reference": func(f *NoChargeFact) { f.Reference = "" }, "raw_PII": func(f *NoChargeFact) { f.Reference = "private@example.test" }, "amount": func(f *NoChargeFact) { f.AmountMinor++ }, "owner": func(f *NoChargeFact) { f.OwnerID = userB }, "order": func(f *NoChargeFact) { f.OrderID = id(21) }, "attempt": func(f *NoChargeFact) { f.AttemptID = id(31) }, "merchant": func(f *NoChargeFact) { f.Merchant = "other" }, "terms": func(f *NoChargeFact) { f.SnapshotHash = "other-terms" }}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) { v := proof; change(&v); require.False(t, factMatches(a, v)) })
	}
}
func TestAttemptSQLClaimReplayScopeAndFrozenMapping(t *testing.T) {
	db, _, j, c, now := attemptFixtureSQL(t)
	ctx := context.Background()
	first, err := j.Claim(ctx, c)
	require.NoError(t, err)
	require.True(t, first.Fresh)
	exec(t, db, `UPDATE users SET verified_email='changed@example.test',revision=2 WHERE id=$1`, userA)
	*now = now.Add(time.Hour)
	replay, err := j.Claim(ctx, c)
	require.NoError(t, err)
	require.False(t, replay.Fresh)
	require.True(t, replay.CreatedAt.Equal(first.CreatedAt))
	require.Equal(t, "owner@example.test", replay.Prepared.UnverifiedServerContext().Mapping.VerifiedEmail)
	wrong := c
	wrong.Merchant = "another"
	_, err = j.Claim(ctx, wrong)
	require.ErrorIs(t, err, ErrAttemptScope)
	wrong = c
	wrong.SnapshotHash = "different"
	_, err = j.Claim(ctx, wrong)
	require.ErrorIs(t, err, orderdraft.ErrInvalid)
	_, err = j.Read(ctx, c.ID, userB)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
	reject(t, db, `UPDATE payment_attempts SET recovery_context=jsonb_set(recovery_context,'{amount_minor}','999') WHERE id=$1`, c.ID)
	reject(t, db, `UPDATE payment_attempts SET merchant='other' WHERE id=$1`, c.ID)
	reject(t, db, `DELETE FROM payment_attempts WHERE id=$1`, c.ID)
}
func TestAttemptSQLConcurrentAccountAndOrderClaim(t *testing.T) {
	db, drafts, j, c, _ := attemptFixtureSQL(t)
	ctx := context.Background()
	saved, err := drafts.Read(ctx, c.OrderID, userA)
	require.NoError(t, err)
	s := saved.Quote.Snapshot()
	second, err := drafts.CreateOrdinary(ctx, DraftCommand{ID: id(21), OwnerID: userA, OfferID: s.Terms.OfferID, SelectedTermsHash: s.TermsHash, Channel: "web", Devices: s.Devices})
	require.NoError(t, err)
	var wg sync.WaitGroup
	fresh := make(chan bool, 4)
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		v := c
		v.ID = id(40 + i)
		if i%2 == 1 {
			v.OrderID = second.ID
		}
		wg.Add(1)
		go func() { defer wg.Done(); a, e := j.Claim(ctx, v); fresh <- a.Fresh; errs <- e }()
	}
	wg.Wait()
	close(fresh)
	close(errs)
	count := 0
	for f := range fresh {
		if f {
			count++
		}
	}
	require.Equal(t, 1, count)
	failures := 0
	for e := range errs {
		if e != nil {
			require.ErrorIs(t, e, ErrActivePurchase)
			failures++
		}
	}
	require.Equal(t, 3, failures)
	var active int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_attempts WHERE state IN ('creating','unknown','pending')`).Scan(&active))
	require.Equal(t, 1, active)
}

func TestActiveAttemptFenceRejectsSecondUnresolvedAttemptAtDatabase(t *testing.T) {
	db, drafts, journal, first, _ := attemptFixtureSQL(t)
	ctx := context.Background()
	saved, err := drafts.Read(ctx, first.OrderID, userA)
	require.NoError(t, err)
	snapshot := saved.Quote.Snapshot()
	second, err := drafts.CreateOrdinary(ctx, DraftCommand{
		ID: id(21), OwnerID: userA, OfferID: snapshot.Terms.OfferID,
		SelectedTermsHash: snapshot.TermsHash, Channel: "web", Devices: snapshot.Devices + 1,
	})
	require.NoError(t, err)
	_, err = journal.Claim(ctx, first)
	require.NoError(t, err)
	// A fresh request for identical terms resumes the active order rather than
	// creating another draft that could later race to open a second invoice.
	reused, err := drafts.CreateOrdinary(ctx, DraftCommand{
		ID: id(22), OwnerID: userA, OfferID: snapshot.Terms.OfferID,
		SelectedTermsHash: snapshot.TermsHash, Channel: "web", Devices: snapshot.Devices,
	})
	require.NoError(t, err)
	require.Equal(t, first.OrderID, reused.ID)
	_, err = db.Exec(`INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state,recovery_context)
	 SELECT $1,$2,user_id,provider,merchant,'creating',jsonb_set(recovery_context,'{order_id}',to_jsonb($2::text),true)
	 FROM payment_attempts WHERE id=$3`, id(31), second.ID, first.ID)
	require.Error(t, err)
}

func TestAttemptSQLUnknownAbandonTTLAndDefiniteRejection(t *testing.T) {
	db, _, j, c, now := attemptFixtureSQL(t)
	ctx := context.Background()
	a, err := j.Claim(ctx, c)
	require.NoError(t, err)
	require.NoError(t, j.MarkUnknown(ctx, c))
	abandoned, err := j.Abandon(ctx, c.ID, userA)
	require.NoError(t, err)
	require.Equal(t, "unknown", abandoned.State)
	*now = now.Add(time.Hour)
	newAttempt := c
	newAttempt.ID = id(31)
	_, err = j.Claim(ctx, newAttempt)
	require.ErrorIs(t, err, ErrActivePurchase)
	require.ErrorIs(t, j.MarkRejected(ctx, c, NoChargeFact{}), ErrNoChargeProof)
	fact := noChargeFixture(a)
	fact.Confirmed = false
	require.ErrorIs(t, j.MarkRejected(ctx, c, fact), ErrNoChargeProof)
	fact = noChargeFixture(a)
	require.NoError(t, j.MarkRejected(ctx, c, fact))
	require.NoError(t, j.MarkRejected(ctx, c, fact))
	a, err = j.Read(ctx, c.ID, userA)
	require.NoError(t, err)
	require.Equal(t, "terminal", a.State)
	require.Equal(t, "definite_no_charge", a.ProviderStatus)
	_, err = j.Claim(ctx, newAttempt)
	require.ErrorIs(t, err, orderdraft.ErrExpired)
	var retained int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_attempts`).Scan(&retained))
	require.Equal(t, 1, retained)
}
func TestAttemptSQLCreatedBindingAndNoDowngrade(t *testing.T) {
	db, _, j, c, _ := attemptFixtureSQL(t)
	ctx := context.Background()
	a, err := j.Claim(ctx, c)
	require.NoError(t, err)
	v := invoiceAttemptFixture(a)
	wrong := v
	wrong.Merchant = "other"
	require.ErrorIs(t, j.RecordCreated(ctx, c, wrong), ErrAttemptScope)
	require.NoError(t, j.RecordCreated(ctx, c, v))
	require.NoError(t, j.RecordCreated(ctx, c, v))
	require.NoError(t, j.MarkUnknown(ctx, c))
	saved, err := j.Read(ctx, c.ID, userA)
	require.NoError(t, err)
	require.Equal(t, "pending", saved.State)
	require.Equal(t, v.ExternalTx, saved.ExternalTx)
	wrong = v
	wrong.ExternalTx = "different-tx"
	require.ErrorIs(t, j.RecordCreated(ctx, c, wrong), ErrAttemptResolution)
	require.ErrorIs(t, j.MarkRejected(ctx, c, noChargeFixture(a)), ErrAttemptResolution)
	reject(t, db, `UPDATE payment_attempts SET external_tx=NULL WHERE id=$1`, c.ID)
	reject(t, db, `UPDATE payment_attempts SET state='creating' WHERE id=$1`, c.ID)
}
func TestAttemptSQLAuthoritativePaidPreventsNoCharge(t *testing.T) {
	db, _, j, c, now := attemptFixtureSQL(t)
	ctx := context.Background()
	a, err := j.Claim(ctx, c)
	require.NoError(t, err)
	q := a.Prepared.UnverifiedServerContext()
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB','synthetic-paid-collision','{"scope":"synthetic_only"}','fixture',$6,$6,$6)`, id(99), c.OrderID, c.OwnerID, c.ID, q.AmountMinor, *now)
	require.ErrorIs(t, j.MarkRejected(ctx, c, noChargeFixture(a)), ErrAttemptResolution)
	saved, err := j.Read(ctx, c.ID, userA)
	require.NoError(t, err)
	require.Equal(t, "creating", saved.State)
	var events int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&events))
	require.Equal(t, 1, events)
}
func TestAttemptSQLAtomicFailureAndContextConstraint(t *testing.T) {
	db, _, j, c, _ := attemptFixtureSQL(t)
	ctx := context.Background()
	exec(t, db, `CREATE FUNCTION fixture_fail_creating() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.status='creating' THEN RAISE EXCEPTION 'fixture unavailable'; END IF; RETURN NEW; END $$;CREATE TRIGGER fixture_attempt_failure BEFORE UPDATE ON orders FOR EACH ROW EXECUTE FUNCTION fixture_fail_creating()`)
	_, err := j.Claim(ctx, c)
	require.Error(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_attempts`).Scan(&count))
	require.Zero(t, count)
	var status string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, c.OrderID).Scan(&status))
	require.Equal(t, "draft", status)
	exec(t, db, `DROP TRIGGER fixture_attempt_failure ON orders;DROP FUNCTION fixture_fail_creating()`)
	require.NoError(t, Verify(ctx, db, Fingerprint()))
	_, err = j.Claim(ctx, c)
	require.NoError(t, err)
	reject(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state,recovery_context) VALUES($1,$2,$3,'fixture','other','creating','{}')`, id(31), c.OrderID, c.OwnerID)
}
