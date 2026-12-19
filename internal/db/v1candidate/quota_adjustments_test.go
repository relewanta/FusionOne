package v1candidate

import (
	"context"
	"math"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/traffic"
)

// No actual role, budget, public trial or PSP refund approval is represented.
type quotaFixtureChangeAuthority struct{}

func (quotaFixtureChangeAuthority) AuthorizeQuotaChange(_ context.Context, revision int64, c QuotaChange) error {
	if revision <= 0 || c.Actor != "fixture_actor" || c.EvidenceRef != "fixture_authorized_change" {
		return ErrCounterProof
	}
	return nil
}
func quotaChange(owner string) QuotaChange {
	return QuotaChange{ID: id(2800), OwnerID: owner, SourceKind: "operator", SourceRef: "fixture_positive_source", Actor: "fixture_actor", Reason: "fixture_only", EvidenceRef: "fixture_authorized_change", Bytes: 5_000_000_000}
}

func TestQuotaAdjustmentSQLAuthorityConcurrentReplayAndImmutableSource(t *testing.T) {
	db, s, _, c, _ := paidQuotaFixture(t)
	ctx := context.Background()
	_, err := s.GrantPaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	change := quotaChange(c.OwnerID)
	_, err = s.ChangeUnused(ctx, change)
	require.ErrorIs(t, err, ErrCounterProof)
	s.SetChangeAuthority(quotaFixtureChangeAuthority{})
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.ChangeUnused(ctx, change); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var credited int64
	var adjustments, grants int
	require.NoError(t, db.QueryRow(`SELECT credited_bytes,(SELECT count(*) FROM traffic_adjustments),(SELECT count(*) FROM bypass_grants) FROM bypass_accounts WHERE user_id=$1`, c.OwnerID).Scan(&credited, &adjustments, &grants))
	require.EqualValues(t, 15_000_000_000, credited)
	require.Equal(t, 1, adjustments)
	require.Equal(t, 2, grants)
	change.ID = id(2801)
	replay, err := s.ChangeUnused(ctx, change)
	require.NoError(t, err)
	require.Equal(t, id(2800), replay.CommandID, "same authorized source cannot be granted again with a new command ID")
	change.ID = id(2800)
	change.Bytes++
	_, err = s.ChangeUnused(ctx, change)
	require.ErrorIs(t, err, ErrQuotaLedger)
	reject(t, db, `UPDATE traffic_adjustments SET signed_bytes=signed_bytes+1`)
	reject(t, db, `DELETE FROM traffic_adjustments`)
}

func TestQuotaAdjustmentSQLUnusedRemovalPreservesUsageAndNoFutureDebt(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	_, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 0, "open_adjustment"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "adjustment_used3"), false)
	require.NoError(t, err)
	require.NoError(t, f.s.RequestCounterClose(ctx, f.owner))
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "adjustment_closed"), true)
	require.NoError(t, err)
	var grantID string
	require.NoError(t, f.db.QueryRow(`SELECT id FROM bypass_grants WHERE source_order=$1`, f.bypassOrder).Scan(&grantID))
	f.s.SetChangeAuthority(quotaFixtureChangeAuthority{})
	change := quotaChange(f.owner)
	change.SourceKind = "unused_correction"
	change.SourceRef = "fixture_confirmed_unused_source"
	change.GrantID = grantID
	change.Bytes = -7_000_000_000
	_, err = f.s.ChangeUnused(ctx, change)
	require.NoError(t, err)
	_, err = f.s.ChangeUnused(ctx, change)
	require.NoError(t, err)
	var credited, used, original, refunded int64
	require.NoError(t, f.db.QueryRow(`SELECT a.credited_bytes,a.billable_used_bytes,g.credited_bytes,g.refunded_unused_bytes FROM bypass_accounts a JOIN bypass_grants g ON g.user_id=a.user_id WHERE g.id=$1`, grantID).Scan(&credited, &used, &original, &refunded))
	require.EqualValues(t, 3_000_000_000, credited)
	require.Equal(t, credited, used)
	require.EqualValues(t, 10_000_000_000, original)
	require.EqualValues(t, 7_000_000_000, refunded)
	// A separately authorized next credit reuses the same exact Credit path;
	// actual paid-source top-up is covered separately by P032.
	next := quotaChange(f.owner)
	next.ID = id(2802)
	next.SourceRef = "fixture_next_credit"
	next.Bytes = 10_000_000_000
	_, err = f.s.ChangeUnused(ctx, next)
	require.NoError(t, err)
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes,billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&credited, &used))
	require.EqualValues(t, 10_000_000_000, credited-used, "removed unused bytes do not become debt on the next credit")
}

func TestQuotaAdjustmentSQLBarrierOverflowAndAtomicFailure(t *testing.T) {
	db, s, _, c, _ := paidQuotaFixture(t)
	ctx := context.Background()
	grant, err := s.GrantPaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	s.SetChangeAuthority(quotaFixtureChangeAuthority{})
	change := quotaChange(c.OwnerID)
	change.Bytes = math.MaxInt64
	_, err = s.ChangeUnused(ctx, change)
	require.ErrorIs(t, err, traffic.ErrInvalidCounter)
	change.SourceKind = "unused_correction"
	change.GrantID = grant.ID
	change.Bytes = -11_000_000_000
	_, err = s.ChangeUnused(ctx, change)
	require.ErrorIs(t, err, ErrQuotaLedger)
	change.Bytes = -1_000_000_000
	exec(t, db, `UPDATE bypass_accounts SET generation_closed=FALSE WHERE user_id=$1`, c.OwnerID)
	_, err = s.ChangeUnused(ctx, change)
	require.ErrorIs(t, err, ErrQuotaBarrier)
	exec(t, db, `UPDATE bypass_accounts SET generation_closed=TRUE WHERE user_id=$1`, c.OwnerID)
	exec(t, db, `CREATE FUNCTION adjustment_fixture_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic-adjustment-failure'; END $$; CREATE TRIGGER adjustment_fixture_fault BEFORE INSERT ON traffic_adjustments FOR EACH ROW EXECUTE FUNCTION adjustment_fixture_fault()`)
	_, err = s.ChangeUnused(ctx, change)
	require.Error(t, err)
	var credited, refunded int64
	require.NoError(t, db.QueryRow(`SELECT a.credited_bytes,g.refunded_unused_bytes FROM bypass_accounts a JOIN bypass_grants g ON g.user_id=a.user_id WHERE g.id=$1`, grant.ID).Scan(&credited, &refunded))
	require.EqualValues(t, 10_000_000_000, credited)
	require.Zero(t, refunded)
	exec(t, db, `DROP TRIGGER adjustment_fixture_fault ON traffic_adjustments`)
	_, err = s.ChangeUnused(ctx, change)
	require.NoError(t, err)
}
