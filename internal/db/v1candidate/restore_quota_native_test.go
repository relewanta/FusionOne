package v1candidate

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type quotaNativeRestoreAck struct {
	Database string `json:"database"`
	Counter  int64  `json:"counter"`
}

func quotaNativeRestorePhase(t *testing.T, phase, database string) quotaNativeRestoreAck {
	t.Helper()
	require.Equal(t, "owned-disposable", os.Getenv("FUSION_P165_NATIVE_DUMP"))
	raw, err := json.Marshal(map[string]string{"phase": phase, "database": database})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile("/tmp/p165-request.json", raw, 0600))
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		raw, err = os.ReadFile("/tmp/p165-" + phase + ".ack")
		if err == nil {
			var ack quotaNativeRestoreAck
			require.NoError(t, json.Unmarshal(raw, &ack))
			return ack
		}
		require.True(t, os.IsNotExist(err))
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("owned quota restore phase deadline")
		}
	}
}

func restoredQuotaFixture(t *testing.T, name string, now *time.Time) (*sql.DB, *QuotaStore, *RestoreSessionReader, string) {
	t.Helper()
	u, err := url.Parse(catalogDSN)
	require.NoError(t, err)
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	a, err := NewPeriodAllocator(t.Context(), db, func() time.Time { return *now }, periodFixtureAuthority{}, periodFixtureAuthority{})
	require.NoError(t, err)
	s, err := NewQuotaStore(t.Context(), a)
	require.NoError(t, err)
	skew := time.Second
	reader, err := NewRestoreSessionReader(db, &skew)
	require.NoError(t, err)
	sales, err := NewSalesStore(db, func() time.Time { return *now }, nil)
	require.NoError(t, err)
	epoch, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	return db, s, reader, epoch
}

func TestRestoreQuotaNativeSQLSurvivedAndLostIndependentBaseline(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("owned native PG fixtures required")
	}
	db, s, v, now := quotaObservationFixture(t)
	s.SetCounterAuthority(quotaFixtureAuthority{})
	v.Sample.RawLifetime = 2_000_000_000
	v.Sample.PeriodCounter = 2_000_000_000
	_, err := s.ObserveCounter(t.Context(), v, false)
	require.NoError(t, err)
	var name string
	require.NoError(t, db.QueryRow(`SELECT current_database()`).Scan(&name))
	require.EqualValues(t, 2_000_000_000, quotaNativeRestorePhase(t, "snapshot", name).Counter)
	*now = now.Add(time.Second)
	v.ObservedAt = *now
	v.Reference = "fixture_counter_post_snapshot"
	v.Sample.RawLifetime = 3_000_000_000
	v.Sample.PeriodCounter = 3_000_000_000
	_, err = s.ObserveCounter(t.Context(), v, false)
	require.NoError(t, err)
	// The controller's independent owned Panel DB advances separately from the
	// Fusion dump. Its old backup has2GB, live surviving DB3GB; no Panel API used.
	survived := quotaNativeRestorePhase(t, "survived", name)
	require.Equal(t, name+"_p165_s", survived.Database)
	require.EqualValues(t, 3_000_000_000, survived.Counter)
	good, quota, goodReader, epoch := restoredQuotaFixture(t, survived.Database, now)
	var before int64
	require.NoError(t, good.QueryRow(`SELECT billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&before))
	require.EqualValues(t, 2_000_000_000, before)
	quota.SetCounterAuthority(quotaFixtureAuthority{})
	old := v
	v.RestoreEpoch = epoch
	v.Reference = "fixture_counter_survived_independent"
	v.Sample.RawLifetime = survived.Counter
	v.Sample.PeriodCounter = survived.Counter
	_, err = quota.ObserveCounter(t.Context(), v, false)
	require.ErrorIs(t, err, ErrCounterProof, "fresh global hold denies observations until security phase")
	// Explicit isolated security-complete fixture, not a product hold-release
	// mechanism. Sales policies remain recovery_hold, no ingress/native workers.
	exec(t, good, `UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1 WHERE singleton`, *now)
	require.ErrorIs(t, goodReader.MarkRestoredQuotaUnknown(t.Context(), epoch, v.OwnerID, "fixture_closed_recovery_phase"), ErrQuotaBarrier)
	_, err = quota.ObserveCounter(t.Context(), old, false)
	require.ErrorIs(t, err, ErrCounterStale)
	for range 3 {
		state, err := quota.ObserveCounter(t.Context(), v, false)
		require.NoError(t, err)
		require.EqualValues(t, 3_000_000_000, state.Billable)
	}
	var allocated int64
	require.NoError(t, good.QueryRow(`SELECT sum(allocated_used_bytes) FROM bypass_grants WHERE user_id=$1`, v.OwnerID).Scan(&allocated))
	require.EqualValues(t, 3_000_000_000, allocated)
	lost := quotaNativeRestorePhase(t, "lost", name)
	require.Equal(t, name+"_p165_l", lost.Database)
	require.EqualValues(t, 2_000_000_000, lost.Counter)
	bad, unknown, reader, heldEpoch := restoredQuotaFixture(t, lost.Database, now)
	// There is no trustworthy no-reset continuity after independent old Panel
	// restore. Its lower2GB cannot stand in for the actual3GB observed before loss.
	ledger := func() string {
		var raw string
		require.NoError(t, bad.QueryRow(`SELECT jsonb_build_object('accounts',(SELECT jsonb_agg(jsonb_build_array(credited_bytes,billable_used_bytes,raw_highwater,effective_highwater,counter_offset,period_highwater,counter_epoch,quota_generation,generation_closed)) FROM bypass_accounts),'grants',(SELECT jsonb_agg(to_jsonb(g) ORDER BY credit_sequence) FROM bypass_grants g),'money',(SELECT jsonb_agg(to_jsonb(f) ORDER BY id) FROM financial_events f))::text`).Scan(&raw))
		return raw
	}
	beforeLedger := ledger()
	var oldState, afterState string
	require.NoError(t, bad.QueryRow(`SELECT applied_state FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&oldState))
	exec(t, bad, `CREATE FUNCTION fail_quota_restore_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.reason='restored_counter_baseline_unverified' THEN RAISE EXCEPTION 'fixture_audit_failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER fail_quota_restore_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_quota_restore_audit()`)
	require.Error(t, reader.MarkRestoredQuotaUnknown(t.Context(), heldEpoch, v.OwnerID, "fixture_independent_panel_baseline_missing"))
	require.NoError(t, bad.QueryRow(`SELECT applied_state FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&afterState))
	require.Equal(t, oldState, afterState)
	exec(t, bad, `DROP TRIGGER fail_quota_restore_audit ON admin_audit; DROP FUNCTION fail_quota_restore_audit()`)

	var wg sync.WaitGroup
	errors := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errors <- reader.MarkRestoredQuotaUnknown(t.Context(), heldEpoch, v.OwnerID, "fixture_independent_panel_baseline_missing")
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	require.Equal(t, beforeLedger, ledger(), "missing tail must not erase usage or debit any source")
	v.RestoreEpoch = heldEpoch
	v.Sample.RawLifetime = lost.Counter
	v.Sample.PeriodCounter = lost.Counter
	v.Reference = "fixture_counter_lost_baseline"
	_, err = unknown.ObserveCounter(t.Context(), v, false)
	require.ErrorIs(t, err, ErrCounterProof)
	require.ErrorIs(t, reader.MarkRestoredQuotaUnknown(t.Context(), epoch, v.OwnerID, "fixture_independent_panel_baseline_missing"), ErrQuotaBarrier)
	require.ErrorIs(t, reader.MarkRestoredQuotaUnknown(t.Context(), heldEpoch, v.OwnerID, "fixture_conflicting_resolution_reference"), ErrQuotaBarrier)
	var state string
	var held bool
	var cases, closed int
	require.NoError(t, bad.QueryRow(`SELECT applied_state FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&state))
	require.Equal(t, "unknown", state)
	require.NoError(t, bad.QueryRow(`SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&held))
	require.True(t, held)
	require.NoError(t, bad.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='quota_resolution' AND safe_diff->>'code'='restored_counter_baseline_unverified'`).Scan(&cases))
	require.Equal(t, 1, cases)
	require.NoError(t, bad.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='recovery_hold'`).Scan(&closed))
	require.Equal(t, 4, closed)
	t.Log("survived independent counter: actual2GB snapshot+1GB recovered once; restored Panel lower2GB: unknown/case/hold, lost1GB UNVERIFIED, ledger unchanged, no future source debit")
}
