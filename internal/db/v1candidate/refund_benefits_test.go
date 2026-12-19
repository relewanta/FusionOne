package v1candidate

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

type refundBenefitFixtureAuthority struct{}

func (refundBenefitFixtureAuthority) AuthorizeRefundBenefit(ctx context.Context, tx *sql.Tx, p actor.Principal, rev int64, c RefundBenefitCommand, now time.Time) error {
	if rev < 1 {
		return actor.ErrForbidden
	}
	if c.UnusedBytes > 0 && c.ResolutionRef != "fixture_approved_unused" {
		return ErrRefundResolution
	}
	return (&salesFixtureAuthority{}).AuthorizeSales(ctx, tx, p, now)
}
func seedBenefitRecovery(t *testing.T, db *sql.DB) {
	t.Helper()
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,false,1) ON CONFLICT(singleton) DO NOTHING`, id(9800))
}
func seedBenefitRefund(t *testing.T, db *sql.DB, order, owner string, n int, amount int64) string {
	t.Helper()
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at) SELECT $1,order_id,user_id,attempt_id,'refund',CASE WHEN $5::bigint=0 THEN amount_minor ELSE $5::bigint END,currency,$4,'{"fixture_confirmed_refund":true}','fixture_verified',paid_at,received_at FROM financial_events WHERE order_id=$2 AND user_id=$3 AND kind='paid'`, id(n), order, owner, "fixture-confirmed-refund/"+id(n), amount)
	return id(n)
}
func TestRefundBenefitSQLUnfulfilledPeriodCancelsOnlyItsSourceAndReplay(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	seedBenefitRecovery(t, db)
	paidPeriodSource(t, db, d, c, *now, 9801)
	first, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	other := c
	other.ID = id(9810)
	paidPeriodSource(t, db, d, other, *now, 9811)
	next, err := a.AllocatePaid(ctx, other.ID, other.OwnerID)
	require.NoError(t, err)
	event := seedBenefitRefund(t, db, c.ID, c.OwnerID, 9820, 0)
	store, err := NewRefundBenefits(a, refundBenefitFixtureAuthority{})
	require.NoError(t, err)
	command := RefundBenefitCommand{OwnerID: c.OwnerID, OrderID: c.ID, RefundEventID: event, Reason: "fixture_refund"}
	owner := salesOwner(*now)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := store.Apply(owner, command); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	replay, err := store.Apply(owner, command)
	require.NoError(t, err)
	require.True(t, replay.Duplicate)
	var periodState string
	var start, end time.Time
	require.NoError(t, db.QueryRow(`SELECT state FROM access_periods WHERE id=$1`, first.ID).Scan(&periodState))
	require.Equal(t, "cancelled", periodState)
	require.NoError(t, db.QueryRow(`SELECT starts_at,ends_at FROM access_periods WHERE id=$1`, next.ID).Scan(&start, &end))
	require.True(t, start.Equal(next.Period.Start))
	require.True(t, end.Equal(next.Period.End))
	again, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "cancelled", again.State)
	foreign := command
	foreign.OwnerID = userB
	_, err = store.Apply(owner, foreign)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
}
func TestRefundBenefitSQLUnfulfilledAddonRevokedWithoutChangingParent(t *testing.T) {
	db, d, a, _, ac, now := addonDraftFixture(t)
	ctx := context.Background()
	seedBenefitRecovery(t, db)
	draft, err := d.CreateAddon(ctx, ac)
	require.NoError(t, err)
	recordAddonPaidFixture(t, db, draft, *now, 9830)
	*now = now.Add(time.Microsecond) // receipt is one microsecond after paid_at
	addon, err := a.ApplyAddon(ctx, draft.ID, draft.OwnerID)
	require.NoError(t, err)
	event := seedBenefitRefund(t, db, draft.ID, draft.OwnerID, 9832, 0)
	store, err := NewRefundBenefits(a, refundBenefitFixtureAuthority{})
	require.NoError(t, err)
	_, err = store.Apply(salesOwner(*now), RefundBenefitCommand{OwnerID: draft.OwnerID, OrderID: draft.ID, RefundEventID: event, Reason: "fixture_refund"})
	require.NoError(t, err)
	replay, err := a.ApplyAddon(ctx, draft.ID, draft.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "revoked", replay.State)
	require.Equal(t, addon.ID, replay.ID)
	terms, err := a.ReadTerms(ctx, draft.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 4, terms.Devices)
}
func TestRefundBenefitSQLUsedSevenGBBarrierAndNextPaidTenHasNoDebt(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	_, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 0, "refund_open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "refund_used3"), false)
	require.NoError(t, err)
	event := seedBenefitRefund(t, f.db, f.bypassOrder, f.owner, 9840, 1) // synthetic agreed money amount, not pricing policy
	store, err := NewRefundBenefits(f.s.a, refundBenefitFixtureAuthority{})
	require.NoError(t, err)
	command := RefundBenefitCommand{OwnerID: f.owner, OrderID: f.bypassOrder, RefundEventID: event, Reason: "fixture_refund", UnusedBytes: 7_000_000_000, ResolutionRef: "fixture_approved_unused"}
	_, err = store.Apply(salesOwner(*f.now), command)
	require.ErrorIs(t, err, ErrRefundResolution)
	require.False(t, plannedQuota(t, f).Native.Enabled)
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "refund_closed"), true)
	require.NoError(t, err)
	_, err = f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "refund_held"))
	require.ErrorIs(t, err, ErrQuotaBarrier)
	result, err := store.Apply(salesOwner(*f.now), command)
	require.NoError(t, err)
	require.EqualValues(t, 7_000_000_000, result.RemovedBytes)
	_, err = store.Apply(salesOwner(*f.now), command)
	require.NoError(t, err)
	var credit, used, withdrawn int64
	require.NoError(t, f.db.QueryRow(`SELECT a.credited_bytes,a.billable_used_bytes,g.refunded_unused_bytes FROM bypass_accounts a JOIN bypass_grants g ON g.user_id=a.user_id WHERE g.source_order=$1`, f.bypassOrder).Scan(&credit, &used, &withdrawn))
	require.EqualValues(t, 3_000_000_000, credit)
	require.Equal(t, credit, used)
	require.EqualValues(t, 7_000_000_000, withdrawn)
	_, err = f.s.GrantPaid(ctx, f.bypassOrder, f.owner)
	require.NoError(t, err) // old paid retry cannot re-credit
	quote, err := f.d.BypassQuote(ctx, id(90))
	require.NoError(t, err)
	fresh, err := f.d.CreateBypass(ctx, BypassDraftCommand{ID: id(9841), OwnerID: f.owner, PackageID: id(90), SelectionHash: quote.Hash(), Channel: "web"})
	require.NoError(t, err)
	recordAddonPaidFixture(t, f.db, fresh, *f.now, 9842)
	_, err = f.s.GrantPaid(ctx, fresh.ID, f.owner)
	require.NoError(t, err)
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes,billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&credit, &used))
	require.EqualValues(t, 10_000_000_000, credit-used)
	_, err = f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "refund_reopen"))
	require.NoError(t, err)
	require.EqualValues(t, 13_000_000_000, *plannedQuota(t, f).Native.TrafficLimitBytes)
}
func TestRefundBenefitSQLAtomicCounterAuditRollback(t *testing.T) {
	db, q, _, c, now := paidQuotaFixture(t)
	ctx := context.Background()
	seedBenefitRecovery(t, db)
	_, err := q.GrantPaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	event := seedBenefitRefund(t, db, c.ID, c.OwnerID, 9850, 0)
	store, err := NewRefundBenefits(q.a, refundBenefitFixtureAuthority{})
	require.NoError(t, err)
	command := RefundBenefitCommand{OwnerID: c.OwnerID, OrderID: c.ID, RefundEventID: event, Reason: "fixture_refund"}
	exec(t, db, `CREATE FUNCTION fail_benefit_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='refund_benefit_applied' THEN RAISE EXCEPTION 'fixture fault'; END IF; RETURN NEW; END $$;CREATE TRIGGER fail_benefit_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_benefit_audit()`)
	_, err = store.Apply(salesOwner(*now), command)
	require.Error(t, err)
	var credit, withdrawn int64
	require.NoError(t, db.QueryRow(`SELECT a.credited_bytes,g.refunded_unused_bytes FROM bypass_accounts a JOIN bypass_grants g ON g.user_id=a.user_id WHERE g.source_order=$1`, c.ID).Scan(&credit, &withdrawn))
	require.EqualValues(t, 10_000_000_000, credit)
	require.Zero(t, withdrawn)
	exec(t, db, `DROP TRIGGER fail_benefit_audit ON admin_audit`)
	_, err = store.Apply(salesOwner(*now), command)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT credited_bytes FROM bypass_accounts WHERE user_id=$1`, c.OwnerID).Scan(&credit))
	require.Zero(t, credit)
}
func TestRefundBenefitSQLFullUnallocatedCannotBeGrantedAfterRefund(t *testing.T) {
	db, q, _, c, now := paidQuotaFixture(t)
	seedBenefitRecovery(t, db)
	event := seedBenefitRefund(t, db, c.ID, c.OwnerID, 9860, 0)
	store, err := NewRefundBenefits(q.a, refundBenefitFixtureAuthority{})
	require.NoError(t, err)
	command := RefundBenefitCommand{OwnerID: c.OwnerID, OrderID: c.ID, RefundEventID: event, Reason: "fixture_refund"}
	_, err = store.Apply(salesOwner(*now), command)
	require.NoError(t, err)
	_, err = q.GrantPaid(context.Background(), c.ID, c.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	var status string
	var grants int
	require.NoError(t, db.QueryRow(`SELECT status,(SELECT count(*) FROM bypass_grants) FROM orders WHERE id=$1`, c.ID).Scan(&status, &grants))
	require.Equal(t, "refunded", status)
	require.Zero(t, grants)
}
func TestRefundBenefitSQLUsedPeriodRetainsAuditedResolution(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	seedBenefitRecovery(t, db)
	paidPeriodSource(t, db, d, c, *now, 9870)
	period, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	_, err = a.ConfirmActivation(ctx, boundary(period, *now))
	require.NoError(t, err)
	event := seedBenefitRefund(t, db, c.ID, c.OwnerID, 9872, 0)
	store, err := NewRefundBenefits(a, refundBenefitFixtureAuthority{})
	require.NoError(t, err)
	command := RefundBenefitCommand{OwnerID: c.OwnerID, OrderID: c.ID, RefundEventID: event, Reason: "fixture_refund"}
	_, err = store.Apply(salesOwner(*now), command)
	require.ErrorIs(t, err, ErrRefundResolution)
	_, err = store.Apply(salesOwner(*now), command)
	require.ErrorIs(t, err, ErrRefundResolution)
	var cancelled bool
	var cases int
	require.NoError(t, db.QueryRow(`SELECT state='cancelled',(SELECT count(*) FROM admin_audit WHERE action='refund_benefit_resolution') FROM access_periods WHERE id=$1`, period.ID).Scan(&cancelled, &cases))
	require.False(t, cancelled)
	require.Equal(t, 1, cases)
}
