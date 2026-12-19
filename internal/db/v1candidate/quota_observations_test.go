package v1candidate

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/traffic"
)

// Synthetic local authority only, not evidence of real counter/terminal support.
type quotaFixtureAuthority struct{}

func (quotaFixtureAuthority) VerifyCounter(s QuotaCounterScope, v QuotaObservation, action string) error {
	if s != v.QuotaCounterScope || !strings.HasPrefix(v.Reference, "fixture_counter_") || (action != "sample" && action != "closed" && action != "open" && action != "reissue") {
		return ErrCounterProof
	}
	return nil
}
func quotaObservationFixture(t *testing.T) (*sql.DB, *QuotaStore, QuotaObservation, *time.Time) {
	return quotaObservationFixtureRef(t, "fixture:quota:identity1")
}
func quotaObservationFixtureRef(t *testing.T, ref string) (*sql.DB, *QuotaStore, QuotaObservation, *time.Time) {
	t.Helper()
	db, s, _, c, now := paidQuotaFixture(t)
	_, err := s.GrantPaid(context.Background(), c.ID, c.OwnerID)
	require.NoError(t, err)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(TRUE,$1,FALSE,$2,1)`, id(2300), *now)
	exec(t, db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'bypass',1,$3,'current')`, id(2301), c.OwnerID, ref)
	// Explicit synthetic native-open state, NOT a production opening mechanism.
	exec(t, db, `UPDATE bypass_accounts SET remote_identity=$2,quota_generation=1,billable_ceiling=credited_bytes,generation_closed=FALSE WHERE user_id=$1`, c.OwnerID, id(2301))
	v := QuotaObservation{QuotaCounterScope: QuotaCounterScope{OwnerID: c.OwnerID, IdentityID: id(2301), RestoreEpoch: id(2300), IdentityEpoch: 1, Generation: 1}, Reference: "fixture_counter_first", ObservedAt: *now, Sample: traffic.CounterSample{IdentityEpoch: 1, Generation: 1, NativeLimit: 10_000_000_000}}
	return db, s, v, now
}
func TestQuotaObservationSQLAuthorityFIFOAndRestoreHold(t *testing.T) {
	db, s, v, _ := quotaObservationFixture(t)
	ctx := context.Background()
	v.Sample.RawLifetime = 12_000_000_000
	v.Sample.PeriodCounter = 12_000_000_000
	v.Sample.NativeLimit = 15_000_000_000
	_, err := s.ObserveCounter(ctx, v, false)
	require.ErrorIs(t, err, ErrCounterProof)
	s.SetCounterAuthority(quotaFixtureAuthority{})
	exec(t, db, `INSERT INTO bypass_grants(id,user_id,source_kind,source_ref,credited_bytes,allocated_used_bytes,refunded_unused_bytes,actor,reason) VALUES($1,$2,'operator','synthetic_second_grant',5000000000,0,0,'fixture','not-real-authority')`, id(2302), v.OwnerID)
	exec(t, db, `UPDATE bypass_accounts SET credited_bytes=15000000000,billable_ceiling=15000000000 WHERE user_id=$1`, v.OwnerID)
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=TRUE`)
	_, err = s.ObserveCounter(ctx, v, false)
	require.ErrorIs(t, err, ErrCounterProof)
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=FALSE`)
	c, err := s.ObserveCounter(ctx, v, false)
	require.NoError(t, err)
	require.EqualValues(t, 12_000_000_000, c.Billable)
	rows, err := db.Query(`SELECT allocated_used_bytes FROM bypass_grants WHERE user_id=$1 ORDER BY credit_sequence`, v.OwnerID)
	require.NoError(t, err)
	defer rows.Close()
	var used []int64
	for rows.Next() {
		var n int64
		require.NoError(t, rows.Scan(&n))
		used = append(used, n)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []int64{10_000_000_000, 2_000_000_000}, used)
}
func TestQuotaObservationSQLConcurrentReplayLimitedTailAndClose(t *testing.T) {
	db, s, v, now := quotaObservationFixture(t)
	ctx := context.Background()
	s.SetCounterAuthority(quotaFixtureAuthority{})
	v.Sample.RawLifetime = 8_000_000_000
	v.Sample.PeriodCounter = 8_000_000_000
	v.Sample.Limited = true
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.ObserveCounter(ctx, v, false); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var samples int
	var used int64
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM traffic_observations),billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&samples, &used))
	require.Equal(t, 1, samples)
	require.EqualValues(t, 10_000_000_000, used)
	v.Reference = "fixture_counter_unsettled_close"
	_, err := s.ObserveCounter(ctx, v, true)
	require.ErrorIs(t, err, ErrQuotaBarrier)
	*now = now.Add(time.Second)
	v.ObservedAt = *now
	v.Reference = "fixture_counter_catchup1"
	v.Sample.RawLifetime = 9_000_000_000
	c, err := s.ObserveCounter(ctx, v, false)
	require.NoError(t, err)
	require.EqualValues(t, 10_000_000_000, c.Billable)
	require.Zero(t, c.Overrun)
	*now = now.Add(time.Second)
	v.ObservedAt = *now
	v.Reference = "fixture_counter_settled_close"
	v.Sample.RawLifetime = 10_000_000_000
	v.Sample.PeriodCounter = 10_000_000_000
	c, err = s.ObserveCounter(ctx, v, true)
	require.NoError(t, err)
	require.True(t, c.Closed)
	exec(t, db, `UPDATE bypass_accounts SET quota_generation=2,generation_closed=FALSE WHERE user_id=$1`, v.OwnerID)
	_, err = s.ObserveCounter(ctx, v, true)
	require.ErrorIs(t, err, ErrCounterStale, "late old-generation proof cannot touch the next generation")
}
func TestQuotaObservationSQLResetAndOldEpochPreserveUsage(t *testing.T) {
	db, s, v, now := quotaObservationFixture(t)
	ctx := context.Background()
	s.SetCounterAuthority(quotaFixtureAuthority{})
	v.Sample.RawLifetime = 3_000_000_000
	v.Sample.PeriodCounter = 3_000_000_000
	_, err := s.ObserveCounter(ctx, v, false)
	require.NoError(t, err)
	*now = now.Add(time.Second)
	v.ObservedAt = *now
	v.Reference = "fixture_counter_reset"
	v.Sample.RawLifetime = 2_000_000_000
	v.Sample.PeriodCounter = 2_000_000_000
	_, err = s.ObserveCounter(ctx, v, false)
	require.ErrorIs(t, err, traffic.ErrInvalidCounter)
	var used, raw int64
	var state string
	require.NoError(t, db.QueryRow(`SELECT billable_used_bytes,raw_highwater,applied_state FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&used, &raw, &state))
	require.EqualValues(t, 3_000_000_000, used)
	require.Equal(t, used, raw)
	require.Equal(t, "unknown", state)
	v.IdentityEpoch = 2
	v.Sample.IdentityEpoch = 2
	_, err = s.ObserveCounter(ctx, v, false)
	require.ErrorIs(t, err, ErrCounterStale)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='quota_resolution'`).Scan(&count))
	require.Equal(t, 1, count)
}
func TestQuotaObservationSQLAtomicFIFOAndJournalFailure(t *testing.T) {
	db, s, v, _ := quotaObservationFixture(t)
	ctx := context.Background()
	s.SetCounterAuthority(quotaFixtureAuthority{})
	exec(t, db, `CREATE FUNCTION quota_sample_fixture_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic-observation-failure'; END $$; CREATE TRIGGER quota_sample_fixture_fault BEFORE INSERT ON traffic_observations FOR EACH ROW EXECUTE FUNCTION quota_sample_fixture_fault()`)
	v.Sample.RawLifetime = 3_000_000_000
	v.Sample.PeriodCounter = 3_000_000_000
	_, err := s.ObserveCounter(ctx, v, false)
	require.Error(t, err)
	var used, allocated int64
	require.NoError(t, db.QueryRow(`SELECT billable_used_bytes,(SELECT SUM(allocated_used_bytes) FROM bypass_grants WHERE user_id=$1) FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&used, &allocated))
	require.Zero(t, used)
	require.Zero(t, allocated)
	exec(t, db, `DROP TRIGGER quota_sample_fixture_fault ON traffic_observations`)
	_, err = s.ObserveCounter(ctx, v, false)
	require.NoError(t, err)
}
