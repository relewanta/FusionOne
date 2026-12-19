package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
	"sync"
	"testing"
	"time"
)

type promoFixtureAuthority struct{}

func (promoFixtureAuthority) AuthorizePromo(_ context.Context, _ *sql.Tx, p actor.Principal, owner string, rev int64, _ string) error {
	if rev < 1 || p.Authorize(actor.Self, owner) != nil {
		return actor.ErrForbidden
	}
	return nil
}
func promoOwner(owner string) context.Context {
	return actor.WithContext(context.Background(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner})
}
func seedPromo(t *testing.T, db *sql.DB, code, kind string, reward, maximum int64, terms promoTerms) {
	t.Helper()
	raw, err := json.Marshal(terms)
	require.NoError(t, err)
	exec(t, db, `INSERT INTO promo_definitions(code,kind,reward,max_uses,only_new,terms) VALUES($1,$2,$3,$4,false,$5)`, code, kind, reward, maximum, string(raw))
}
func promoFixture(t *testing.T) (*sql.DB, *DraftStore, *PeriodAllocator, *PromoStore, DraftCommand, *time.Time) {
	t.Helper()
	db, d, c, now, a := periodFixture(t)
	s, err := NewPromoStore(d, a, promoFixtureAuthority{})
	require.NoError(t, err)
	seedPromo(t, db, "DEMO20", "discount", 20, 2, promoTerms{TariffIDs: []string{c.OfferID}})
	return db, d, a, s, c, now
}
func TestPromoSQLGrantReservationScopeTTLAndFailedAttemptContinuation(t *testing.T) {
	db, d, _, s, c, now := promoFixture(t)
	owner := promoOwner(c.OwnerID)
	grant, err := s.Redeem(owner, c.OwnerID, "demo20")
	require.NoError(t, err)
	replay, err := s.Redeem(owner, c.OwnerID, "DEMO20")
	require.NoError(t, err)
	require.Equal(t, grant.Ref, replay.Ref)
	c.GrantRef = grant.Ref
	exec(t, db, `UPDATE promo_definitions SET reward=99,terms='{"tariff_ids":[]}' WHERE code='DEMO20'`)
	draft, err := d.CreateOrdinary(owner, c)
	require.NoError(t, err)
	require.EqualValues(t, 163, draft.Quote.Snapshot().AmountMinor)
	seedOpenSalesFixture(t, db)
	j, err := NewAttemptJournal(d)
	require.NoError(t, err)
	command := AttemptCommand{id(11001), c.ID, c.OwnerID, "fixture", "fixture", draft.Quote.Hash()}
	first, err := j.Claim(owner, command)
	require.NoError(t, err)
	require.NoError(t, j.MarkRejected(owner, command, noChargeFixture(first)))
	command.ID = id(11002)
	_, err = j.Claim(owner, command)
	require.NoError(t, err)
	require.ErrorIs(t, s.Release(owner, c.OwnerID, c.ID, "owner_abandon"), ErrPromoReserved)
	*now = now.Add(time.Hour)
	require.NoError(t, j.MarkUnknown(owner, command))
	require.ErrorIs(t, s.Release(owner, c.OwnerID, c.ID, "expired"), ErrPromoReserved)
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM promo_reservations WHERE grant_ref=$1`, grant.Ref).Scan(&state))
	require.Equal(t, "reserved", state)
}

func TestPromoSQLMissingProviderTimeUsesOnlyProvenBounds(t *testing.T) {
	for _, mode := range []string{"before_expiry", "at_expiry", "clock_reversed"} {
		t.Run(mode, func(t *testing.T) {
			db, drafts, _, promos, command, now := promoFixture(t)
			until := now.Add(10 * time.Minute)
			exec(t, db, `UPDATE promo_definitions SET grant_valid_until=$1 WHERE code='DEMO20'`, until)
			owner := promoOwner(command.OwnerID)
			grant, err := promos.Redeem(owner, command.OwnerID, "DEMO20")
			require.NoError(t, err)
			command.GrantRef = grant.Ref
			draft, err := drafts.CreateOrdinary(owner, command)
			require.NoError(t, err)
			seedOpenSalesFixture(t, db)
			journal, err := NewAttemptJournal(drafts)
			require.NoError(t, err)
			attempt, err := journal.Claim(owner, AttemptCommand{id(11401), draft.ID, draft.OwnerID, "fixture", "fixture", draft.Quote.Hash()})
			require.NoError(t, err)
			confirmation := until.Add(-time.Microsecond)
			if mode == "at_expiry" {
				confirmation = until
			}
			if mode == "clock_reversed" {
				confirmation = attempt.CreatedAt.Add(-time.Microsecond)
			}
			tx, err := db.BeginTx(t.Context(), nil)
			require.NoError(t, err)
			valid, err := consumePromo(t.Context(), tx, attempt, id(11402), time.Time{}, confirmation, confirmation)
			require.NoError(t, err)
			require.NoError(t, tx.Commit())
			require.Equal(t, mode == "before_expiry", valid)
			var state string
			require.NoError(t, db.QueryRow(`SELECT state FROM promo_grants WHERE ref=$1`, grant.Ref).Scan(&state))
			if valid {
				require.Equal(t, "consumed", state)
			} else {
				require.Equal(t, "available", state)
			}
		})
	}
}
func TestPromoSQLDaysConcurrentGrantAndAuditRollback(t *testing.T) {
	db, _, a, s, c, now := promoFixture(t)
	var raw []byte
	require.NoError(t, db.QueryRow(`SELECT ordinary_policy FROM product_policy WHERE singleton`).Scan(&raw))
	policy := catalog.ServerPolicy{ID: id(1), Revision: 1, IncludedDevices: 3}
	var groups struct {
		Squads []string `json:"squad_uuids"`
	}
	require.NoError(t, json.Unmarshal(raw, &groups))
	policy.SquadUUIDs = groups.Squads
	// Use the actual existing catalog policy identity/revision, not a new routing default.
	require.NoError(t, db.QueryRow(`SELECT id,revision,included_devices FROM product_policy WHERE singleton`).Scan(&policy.ID, &policy.Revision, &policy.IncludedDevices))
	seedPromo(t, db, "DAYS3", "days", 3, 1, promoTerms{DayPolicy: &policy})
	exec(t, db, `CREATE FUNCTION fail_promo_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='promo_redeemed' THEN RAISE EXCEPTION 'fixture fault'; END IF; RETURN NEW; END $$;CREATE TRIGGER fail_promo_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_promo_audit()`)
	_, err := s.Redeem(promoOwner(c.OwnerID), c.OwnerID, "DAYS3")
	require.Error(t, err)
	var uses, rights int
	require.NoError(t, db.QueryRow(`SELECT current_uses,(SELECT count(*) FROM access_periods) FROM promo_definitions WHERE code='DAYS3'`).Scan(&uses, &rights))
	require.Zero(t, uses)
	require.Zero(t, rights)
	exec(t, db, `DROP TRIGGER fail_promo_audit ON admin_audit`)
	exec(t, db, `DROP FUNCTION fail_promo_audit()`)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,false,1)`, id(11300))
	exec(t, db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture:promo-days:ordinary','current')`, id(11301), c.OwnerID)
	_, err = NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	driver := &queueFixtureDriver{now: now, unknown: true}
	a.activation = nil // startup fixture: replace the dummy verifier with the sole queue before any successful grant
	queue, err := NewVPNQueue(context.Background(), a, VPNQueuePolicy{Lease: 10 * time.Second, RetryDelay: time.Second}, driver)
	require.NoError(t, err)
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := s.Redeem(promoOwner(c.OwnerID), c.OwnerID, "DAYS3"); errs <- e }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	require.NoError(t, db.QueryRow(`SELECT current_uses,(SELECT count(*) FROM access_periods WHERE source_kind='promo_days') FROM promo_definitions WHERE code='DAYS3'`).Scan(&uses, &rights))
	require.Equal(t, 1, uses)
	require.Equal(t, 1, rights)
	ids, err := queue.Due(context.Background(), 10)
	require.NoError(t, err)
	require.NotEmpty(t, ids)
	_, err = queue.RunOnce(context.Background(), ids[0])
	require.ErrorIs(t, err, ErrVPNUnknown)
	_, err = s.Redeem(promoOwner(c.OwnerID), c.OwnerID, "DAYS3")
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT current_uses,(SELECT count(*) FROM access_periods WHERE source_kind='promo_days') FROM promo_definitions WHERE code='DAYS3'`).Scan(&uses, &rights))
	require.Equal(t, 1, uses)
	require.Equal(t, 1, rights)
	var money int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&money))
	require.Zero(t, money)
}
func TestPromoSQLGlobalStockConcurrentOwnersAndQuoteRollback(t *testing.T) {
	db, d, _, s, c, _ := promoFixture(t)
	exec(t, db, `UPDATE promo_definitions SET max_uses=1 WHERE code='DEMO20'`)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, owner := range []string{userA, userB} {
		wg.Add(1)
		go func(owner string) { defer wg.Done(); _, e := s.Redeem(promoOwner(owner), owner, "DEMO20"); errs <- e }(owner)
	}
	wg.Wait()
	close(errs)
	passed, denied := 0, 0
	for e := range errs {
		if e == nil {
			passed++
		} else {
			require.ErrorIs(t, e, ErrPromoGrant)
			denied++
		}
	}
	require.Equal(t, 1, passed)
	require.Equal(t, 1, denied)
	var ref, owner string
	require.NoError(t, db.QueryRow(`SELECT ref,user_id FROM promo_grants`).Scan(&ref, &owner))
	if owner != c.OwnerID {
		c.OwnerID = owner
	}
	c.GrantRef = ref
	c.Devices = 3
	exec(t, db, `UPDATE promo_definitions SET reward=100 WHERE code='DEMO20'`)
	// Frozen grant remains20%; a second economic order cannot silently reuse it.
	_, err := d.CreateOrdinary(promoOwner(owner), c)
	require.NoError(t, err)
	c.ID = id(11100)
	_, err = d.CreateOrdinary(promoOwner(owner), c)
	require.ErrorIs(t, err, ErrPromoReserved)
	var orders int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM orders WHERE id=$1`, c.ID).Scan(&orders))
	require.Zero(t, orders)
}
func TestPromoSQLLateOldAndNewPaidRetainMoneyOnlyOneDiscountRight(t *testing.T) {
	db, checkout, j, base, sim, _, now := checkoutFixture(t, true)
	ctx := context.Background()
	a, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, periodFixtureAuthority{}, periodFixtureAuthority{})
	require.NoError(t, err)
	s, err := NewPromoStore(j.drafts, a, promoFixtureAuthority{})
	require.NoError(t, err)
	seedPromo(t, db, "DEMO20", "discount", 20, 1, promoTerms{})
	grant, err := s.Redeem(promoOwner(base.OwnerID), base.OwnerID, "DEMO20")
	require.NoError(t, err)
	reader, err := NewCatalogReader(ctx, db)
	require.NoError(t, err)
	terms, err := reader.Select(ctx, id(2))
	require.NoError(t, err)
	dc := DraftCommand{ID: id(11200), OwnerID: base.OwnerID, OfferID: id(2), SelectedTermsHash: terms.Hash(), Channel: "web", Devices: 4, GrantRef: grant.Ref}
	oldDraft, err := j.drafts.CreateOrdinary(ctx, dc)
	require.NoError(t, err)
	old := base
	old.ID = id(11201)
	old.OrderID = oldDraft.ID
	old.SnapshotHash = oldDraft.Quote.Hash()
	sim.mode.Store("lost_response")
	_, err = checkout.Open(ctx, old)
	require.ErrorIs(t, err, ErrAttemptResolution)
	oldRecord, err := j.Read(ctx, old.ID, old.OwnerID)
	require.NoError(t, err)
	proof := noChargeFixture(oldRecord)
	proof.Origin = "verified_registry"
	require.NoError(t, j.MarkRejected(ctx, old, proof)) // deliberately contradictory synthetic registry evidence
	require.NoError(t, s.Release(promoOwner(old.OwnerID), old.OwnerID, old.OrderID, "verified_no_charge"))
	dc.ID = id(11202)
	fresh, err := j.drafts.CreateOrdinary(ctx, dc)
	require.NoError(t, err)
	next := base
	next.ID = id(11203)
	next.OrderID = fresh.ID
	next.SnapshotHash = fresh.Quote.Hash()
	newTx := id(11204)
	sim.mu.Lock()
	sim.nextTransaction = newTx
	sim.mu.Unlock()
	sim.mode.Store("success")
	_, err = checkout.Open(ctx, next)
	require.NoError(t, err)
	sim.mode.Store("confirmed")
	m, err := NewMoneyStore(j)
	require.NoError(t, err)
	provider := checkout.provider.(*payment.ExactPlatega)
	for _, entry := range []struct {
		c  AttemptCommand
		tx string
	}{{old, checkoutTx}, {next, newTx}} {
		record, e := j.Read(ctx, entry.c.ID, entry.c.OwnerID)
		require.NoError(t, e)
		status, e := provider.Lookup(ctx, exactAttemptContext(record), entry.tx)
		require.NoError(t, e)
		_, e = m.RecordVerified(ctx, status, ServerPaidTime{Provider: "platega", Merchant: checkoutMerchant, Transaction: entry.tx, Reference: "fixture_paid_time", PaidAt: *now, Known: true})
		require.NoError(t, e)
	}
	_, err = a.AllocatePaid(ctx, old.OrderID, old.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	period, err := a.AllocatePaid(ctx, next.OrderID, next.OwnerID)
	require.NoError(t, err)
	_, err = a.ConfirmActivation(ctx, boundary(period, *now))
	require.NoError(t, err)
	view, err := a.ReadTerms(ctx, next.OwnerID)
	require.NoError(t, err)
	addon, err := j.drafts.CreateAddon(ctx, AddonDraftCommand{ID: id(11205), OwnerID: next.OwnerID, PeriodID: period.ID, Channel: "web", Quantity: 1, ExpectedPeriodRevision: view.Current.PeriodRevision, ExpectedAnchorVersion: view.Current.AnchorVersion, ExpectedBaseLimit: view.Devices})
	require.NoError(t, err)
	require.Nil(t, addon.Quote.Snapshot().Discount)
	require.EqualValues(t, 103, addon.Quote.Snapshot().AmountMinor, "ordinary discount must not leak into new seats")
	var money, rights, consumed int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE kind='paid'),(SELECT count(*) FROM access_periods),(SELECT count(*) FROM promo_grants WHERE state='consumed')`).Scan(&money, &rights, &consumed))
	require.Equal(t, 2, money)
	require.Equal(t, 1, rights)
	require.Equal(t, 1, consumed)
	require.EqualValues(t, 2, sim.creates.Load())
}
func TestPromoSQLGrantExpiryAndMinimumStayExplicit(t *testing.T) {
	db, d, _, s, c, now := promoFixture(t)
	exec(t, db, `UPDATE promo_definitions SET grant_valid_until=$1,reward=100 WHERE code='DEMO20'`, now.Add(time.Second))
	g, err := s.Redeem(promoOwner(c.OwnerID), c.OwnerID, "DEMO20")
	require.NoError(t, err)
	c.GrantRef = g.Ref
	_, err = d.CreateOrdinary(context.Background(), c)
	require.EqualError(t, err, "zero_amount_requires_resolution")
	var reservations int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM promo_reservations`).Scan(&reservations))
	require.Zero(t, reservations)
	*now = now.Add(time.Second)
	_, err = d.CreateOrdinary(context.Background(), c)
	require.ErrorIs(t, err, ErrPromoGrant)
	_, err = d.Read(context.Background(), c.ID, c.OwnerID)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
}
