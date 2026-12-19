package v1candidate

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
)

func TestPaidApplicationSQLQuotaConcurrentReplayAndBinding(t *testing.T) {
	db, quota, _, cmd, _ := paidQuotaFixture(t)
	worker, err := NewPaidApplicationWorker(quota.a, 10, "paid-quota-test")
	require.NoError(t, err)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "paid-quota-test"})
	require.NoError(t, worker.Run(ctx), "unbound worker must leave GB jobs pending")
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM bypass_grants`).Scan(&count))
	require.Zero(t, count)
	_, err = worker.WithQuota(nil)
	require.ErrorIs(t, err, ErrQuotaLedger)
	_, err = worker.WithQuota(&QuotaStore{a: &PeriodAllocator{}})
	require.ErrorIs(t, err, ErrQuotaLedger)
	bound, err := worker.WithQuota(quota)
	require.NoError(t, err)
	require.ErrorIs(t, bound.Run(t.Context()), actor.ErrForbidden)
	var wg sync.WaitGroup
	results := make(chan error, 6)
	for range 6 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- bound.Run(ctx) }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	restarted, err := NewPaidApplicationWorker(quota.a, 10, "paid-quota-test")
	require.NoError(t, err)
	restarted, err = restarted.WithQuota(quota)
	require.NoError(t, err)
	require.NoError(t, restarted.Run(ctx))
	var credited, used, generation int64
	var closed bool
	var job, order string
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM bypass_grants),credited_bytes,billable_used_bytes,quota_generation,generation_closed,(SELECT state FROM fulfillment_jobs WHERE order_id=$2),(SELECT status FROM orders WHERE id=$2) FROM bypass_accounts WHERE user_id=$1`, cmd.OwnerID, cmd.ID).Scan(&count, &credited, &used, &generation, &closed, &job, &order))
	require.Equal(t, 1, count)
	require.EqualValues(t, 10_000_000_000, credited)
	require.Zero(t, used)
	require.Zero(t, generation)
	require.True(t, closed, "ledger credit alone cannot open native traffic")
	require.Equal(t, "allocated", job)
	require.Equal(t, "access_pending", order)
}

func TestPaidApplicationSQLQuotaHoldAndAtomicRetry(t *testing.T) {
	for _, scenario := range []string{"hold", "ledger_failure"} {
		t.Run(scenario, func(t *testing.T) {
			db, quota, _, cmd, now := paidQuotaFixture(t)
			worker, err := NewPaidApplicationWorker(quota.a, 10, "paid-quota-test")
			require.NoError(t, err)
			worker, err = worker.WithQuota(quota)
			require.NoError(t, err)
			ctx := actor.WithContext(context.Background(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "paid-quota-test"})
			if scenario == "hold" {
				exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(TRUE,$1,TRUE,NULL,1)`, id(2400))
				require.ErrorIs(t, worker.Run(ctx), ErrQuotaBarrier)
			} else {
				exec(t, db, `CREATE FUNCTION paid_worker_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic-ledger-failure'; END $$; CREATE TRIGGER paid_worker_fault BEFORE INSERT ON bypass_grants FOR EACH ROW EXECUTE FUNCTION paid_worker_fault()`)
				require.Error(t, worker.Run(ctx))
			}
			var grants, events int
			var job string
			require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM bypass_grants),(SELECT count(*) FROM financial_events),(SELECT state FROM fulfillment_jobs WHERE order_id=$1)`, cmd.ID).Scan(&grants, &events, &job))
			require.Zero(t, grants)
			require.Equal(t, 1, events)
			require.Equal(t, "pending", job)
			if scenario == "hold" {
				exec(t, db, `UPDATE security_recovery_state SET recovery_hold=FALSE,restore_completed_at=$1`, *now)
			} else {
				exec(t, db, `DROP TRIGGER paid_worker_fault ON bypass_grants`)
			}
			require.NoError(t, worker.Run(ctx))
			require.NoError(t, worker.Run(ctx))
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM bypass_grants`).Scan(&grants))
			require.Equal(t, 1, grants)
		})
	}
}
