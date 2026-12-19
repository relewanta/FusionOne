package v1candidate

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func paidQuotaFixture(t *testing.T) (*sql.DB, *QuotaStore, *DraftStore, BypassDraftCommand, *time.Time) {
	t.Helper()
	db, d, c, now := bypassDraftFixture(t)
	ctx := context.Background()
	q, err := d.CreateBypass(ctx, c)
	require.NoError(t, err)
	*now = now.Add(3 * time.Second)
	exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state,provider_status) VALUES($1,$2,$3,'fixture','fixture',$4,'terminal','CONFIRMED')`, id(2200), c.ID, c.OwnerID, id(2200))
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB',$6,'{"synthetic_only":true}','fixture-verified',$7,$8,$9)`, id(2201), c.ID, c.OwnerID, id(2200), q.Quote.Snapshot().AmountMinor, "fixture-paid/"+c.ID, now.Add(-2*time.Second), now.Add(-time.Second), *now)
	exec(t, db, `UPDATE orders SET status='paid' WHERE id=$1`, c.ID)
	exec(t, db, `INSERT INTO fulfillment_jobs(order_id,user_id,paid_event_id,state,created_at,updated_at) VALUES($1,$2,$3,'pending',$4,$4)`, c.ID, c.OwnerID, id(2201), *now)
	a, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	store, err := NewQuotaStore(ctx, a)
	require.NoError(t, err)
	return db, store, d, c, now
}
func TestQuotaGrantSQLConcurrentReplayAndExpiryPreserveCredits(t *testing.T) {
	db, s, _, c, now := paidQuotaFixture(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.GrantPaid(ctx, c.ID, c.OwnerID); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var grants int
	var credited, used int64
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM bypass_grants),credited_bytes,billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, c.OwnerID).Scan(&grants, &credited, &used))
	require.Equal(t, 1, grants)
	require.EqualValues(t, 10_000_000_000, credited)
	require.Zero(t, used)
	*now = now.Add(400 * 24 * time.Hour)
	_, err := s.GrantPaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err, "expired quote/subscription does not duplicate or expire owned GB")
	require.NoError(t, db.QueryRow(`SELECT credited_bytes FROM bypass_accounts WHERE user_id=$1`, c.OwnerID).Scan(&credited))
	require.EqualValues(t, 10_000_000_000, credited)
	_, err = s.GrantPaid(ctx, c.ID, userB)
	require.Error(t, err)
	var state string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, c.ID).Scan(&state))
	require.Equal(t, "access_pending", state, "ledger credit alone does not prove native delivery")
}
func TestQuotaGrantSQLAtomicSourceFailureAndCounterBarrier(t *testing.T) {
	db, s, _, c, _ := paidQuotaFixture(t)
	ctx := context.Background()
	exec(t, db, `CREATE FUNCTION quota_fixture_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic-grant-failure'; END $$; CREATE TRIGGER quota_fixture_fault BEFORE INSERT ON bypass_grants FOR EACH ROW EXECUTE FUNCTION quota_fixture_fault()`)
	_, err := s.GrantPaid(ctx, c.ID, c.OwnerID)
	require.Error(t, err)
	var accounts, grants, events int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM bypass_accounts),(SELECT count(*) FROM bypass_grants),(SELECT count(*) FROM financial_events)`).Scan(&accounts, &grants, &events))
	require.Zero(t, accounts)
	require.Zero(t, grants)
	require.Equal(t, 1, events, "money fact survives failed delivery")
	exec(t, db, `DROP TRIGGER quota_fixture_fault ON bypass_grants`)
	exec(t, db, `INSERT INTO bypass_accounts(user_id,credited_bytes,billable_used_bytes,raw_highwater,counter_offset,counter_epoch,quota_generation,applied_state,generation_closed) VALUES($1,0,0,0,0,1,1,'pending',FALSE)`, c.OwnerID)
	_, err = s.GrantPaid(ctx, c.ID, c.OwnerID)
	require.ErrorIs(t, err, ErrQuotaBarrier)
	var job string
	require.NoError(t, db.QueryRow(`SELECT state FROM fulfillment_jobs WHERE order_id=$1`, c.ID).Scan(&job))
	require.Equal(t, "pending", job)
	exec(t, db, `UPDATE bypass_accounts SET generation_closed=TRUE WHERE user_id=$1`, c.OwnerID)
	_, err = s.GrantPaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
}
func TestQuotaGrantSQLChangedAccountKeepsMoneyInResolution(t *testing.T) {
	db, s, _, c, _ := paidQuotaFixture(t)
	ctx := context.Background()
	exec(t, db, `UPDATE users SET access_state='banned',disabled_reason='synthetic',revision=revision+1 WHERE id=$1`, c.OwnerID)
	_, err := s.GrantPaid(ctx, c.ID, c.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	_, err = s.GrantPaid(ctx, c.ID, c.OwnerID)
	require.ErrorIs(t, err, ErrAllocationResolution)
	var grants, events, cases int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM bypass_grants),(SELECT count(*) FROM financial_events),(SELECT count(*) FROM admin_audit WHERE action='quota_resolution')`).Scan(&grants, &events, &cases))
	require.Zero(t, grants)
	require.Equal(t, 1, events)
	require.Equal(t, 1, cases)
}

func TestQuotaGrantSQLRecoveryHoldPausesNewCredit(t *testing.T) {
	db, s, _, c, now := paidQuotaFixture(t)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(TRUE,$1,TRUE,NULL,1)`, id(2400))
	_, err := s.GrantPaid(context.Background(), c.ID, c.OwnerID)
	require.ErrorIs(t, err, ErrQuotaBarrier)
	var grants int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM bypass_grants`).Scan(&grants))
	require.Zero(t, grants)
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=FALSE,restore_completed_at=$1`, *now)
	_, err = s.GrantPaid(context.Background(), c.ID, c.OwnerID)
	require.NoError(t, err)
}
