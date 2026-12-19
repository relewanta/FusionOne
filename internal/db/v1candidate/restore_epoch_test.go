package v1candidate

import (
	"context"
	"database/sql"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestRestoreEpochSQLFreshRepeatedRestartAndPaidRights(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	paidPeriodSource(t, db, d, c, *now, 69301)
	_, err := a.AllocatePaid(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	store, _, _ := fixtureSales(t, db, now)
	seedOpenSalesFixture(t, db)
	snapshot := func() string {
		var raw string
		require.NoError(t, db.QueryRow(`SELECT jsonb_build_object('money',(SELECT jsonb_agg(to_jsonb(f) ORDER BY id) FROM financial_events f),'rights',(SELECT jsonb_agg(to_jsonb(p) ORDER BY id) FROM access_periods p))::text`).Scan(&raw))
		return raw
	}
	before := snapshot()
	var previous string
	for i := 0; i < 2; i++ {
		epoch, e := store.BeginRestore(t.Context())
		require.NoError(t, e)
		require.NotEqual(t, previous, epoch)
		require.NotEqual(t, uuid.Nil.String(), epoch)
		var persisted string
		var hold bool
		var completed sql.NullTime
		var revision int64
		require.NoError(t, db.QueryRow(`SELECT restore_epoch,recovery_hold,restore_completed_at,revision FROM security_recovery_state WHERE singleton`).Scan(&persisted, &hold, &completed, &revision))
		require.Equal(t, epoch, persisted)
		require.True(t, hold)
		require.False(t, completed.Valid)
		require.EqualValues(t, 2+i, revision)
		var closed int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='recovery_hold'`).Scan(&closed))
		require.Equal(t, 4, closed)
		require.Equal(t, before, snapshot(), "fresh epoch must not rewrite paid money/rights")
		restarted, _, _ := fixtureSales(t, db, now)
		require.NoError(t, restarted.Prepare(t.Context()))
		require.NoError(t, db.QueryRow(`SELECT restore_epoch FROM security_recovery_state WHERE singleton`).Scan(&persisted))
		require.Equal(t, epoch, persisted, "ordinary Prepare does not rotate epoch or reopen ingress")
		previous = epoch
	}
}
func TestRestoreEpochSQLConcurrentAndPaidBytesPreserved(t *testing.T) {
	db, q, _, c, now := paidQuotaFixture(t)
	_, err := q.GrantPaid(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	store, _, _ := fixtureSales(t, db, now)
	var before string
	require.NoError(t, db.QueryRow(`SELECT jsonb_agg(to_jsonb(g) ORDER BY id)::text FROM bypass_grants g`).Scan(&before))
	var initialEpoch string
	require.ErrorIs(t, db.QueryRow(`SELECT restore_epoch FROM security_recovery_state WHERE singleton`).Scan(&initialEpoch), sql.ErrNoRows, "this fixture exercises fresh bootstrap without a recovery row")
	const workers = 4
	epochs := make(chan string, workers)
	errs := make(chan error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			epoch, e := store.BeginRestore(context.Background())
			epochs <- epoch
			errs <- e
		}()
	}
	close(start)
	wg.Wait()
	close(epochs)
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	unique := map[string]bool{}
	for epoch := range epochs {
		require.NotEmpty(t, epoch)
		require.False(t, unique[epoch])
		unique[epoch] = true
	}
	var current string
	var hold bool
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT restore_epoch,recovery_hold,revision FROM security_recovery_state WHERE singleton`).Scan(&current, &hold, &revision))
	require.True(t, unique[current])
	require.True(t, hold)
	require.EqualValues(t, workers, revision)
	var after string
	require.NoError(t, db.QueryRow(`SELECT jsonb_agg(to_jsonb(g) ORDER BY id)::text FROM bypass_grants g`).Scan(&after))
	require.Equal(t, before, after)
	var audit int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='sales_recovery_hold'`).Scan(&audit))
	require.Equal(t, workers, audit)
}
func TestRestoreEpochSQLAuditFailureRollsBackClosedTransition(t *testing.T) {
	db, _, _, _, now := draftFixture(t)
	seedOpenSalesFixture(t, db)
	store, _, _ := fixtureSales(t, db, now)
	var before string
	require.NoError(t, db.QueryRow(`SELECT row_to_json(s)::text FROM security_recovery_state s`).Scan(&before))
	exec(t, db, `CREATE FUNCTION fixture_reject_restore_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='sales_recovery_hold' THEN RAISE EXCEPTION 'synthetic_audit_unavailable'; END IF; RETURN NEW; END $$; CREATE TRIGGER fixture_reject_restore_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fixture_reject_restore_audit()`)
	epoch, err := store.BeginRestore(t.Context())
	require.Error(t, err)
	require.Empty(t, epoch)
	var after string
	require.NoError(t, db.QueryRow(`SELECT row_to_json(s)::text FROM security_recovery_state s`).Scan(&after))
	require.Equal(t, before, after)
	var open int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='open'`).Scan(&open))
	require.Equal(t, 4, open)
}
