package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
)

type recoveryProbeDriver struct {
	*queueFixtureDriver
	db *sql.DB
}

func (d recoveryProbeDriver) Write(ctx context.Context, s VPNWriteScope) (VPNCompletion, error) {
	// With MaxOpenConns(1), this also proves the native call holds no DB connection.
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return VPNCompletion{}, err
	}
	var n int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE NOWAIT`, s.OwnerID).Scan(&n)
	tx.Rollback()
	if err != nil {
		return VPNCompletion{}, err
	}
	return d.queueFixtureDriver.Write(ctx, s)
}
func recoveryWorkerContext() context.Context {
	return actor.WithContext(context.Background(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "fixture-recovery-worker"})
}
func TestRecoveryWorkerSQL1000DueLocalNoopNativeBenchmark(t *testing.T) {
	f := quotaNativeSetup(t)
	f.db.SetMaxOpenConns(1)
	p, err := NewTransitionProcessor(f.s.a)
	require.NoError(t, err)
	p.clock = func(context.Context, *sql.Tx) (time.Time, error) { return *f.now, nil }
	f.q.driver = recoveryProbeDriver{f.driver, f.db}
	exec(t, f.db, `INSERT INTO users(id,access_state,disabled_reason,revision) SELECT ('aa000000-0000-4000-8000-'||lpad(i::text,12,'0'))::uuid,'disabled','fixture',1 FROM generate_series(1,1000)i`)
	exec(t, f.db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) SELECT ('bb000000-0000-4000-8000-'||right(id::text,12))::uuid,id,'ordinary',1,'fixture:recovery:'||id::text,'current' FROM users WHERE id::text LIKE 'aa000000-%'`)
	due := f.now.Add(-time.Minute)
	exec(t, f.db, `INSERT INTO vpn_projection(identity_id,desired_generation,applied_generation,desired,phase,next_attempt_at,oldest_due_at) SELECT id,1,0,'{}','idle',$1,$1 FROM remote_identities WHERE user_id::text LIKE 'aa000000-%'`, due)
	var moneyBefore int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&moneyBefore))
	worker, err := NewRecoveryWorker(p, f.q, "fixture-recovery-worker", RecoveryPolicy{Batch: 100, MaxBatches: 10, Timeout: 2 * time.Minute, AttemptTimeout: 2 * time.Second}, func(context.Context, string) error { return nil })
	require.NoError(t, err)
	start := time.Now()
	result, err := worker.Run(recoveryWorkerContext())
	elapsed := time.Since(start)
	require.NoError(t, err)
	require.Equal(t, 1000, result.Attempted)
	require.Equal(t, 1000, result.Applied)
	require.False(t, result.More)
	var terminal, moneyAfter int
	var earliest, latest time.Time
	require.NoError(t, f.db.QueryRow(`SELECT count(*),min(oldest_due_at),max(oldest_due_at) FROM vpn_projection WHERE identity_id::text LIKE 'bb000000-%' AND phase='terminal' AND applied_generation=desired_generation`).Scan(&terminal, &earliest, &latest))
	require.Equal(t, 1000, terminal)
	require.Equal(t, due, earliest)
	require.Equal(t, due, latest)
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&moneyAfter))
	require.Equal(t, moneyBefore, moneyAfter)
	t.Logf("LOCAL_SQL_NOOP_NATIVE benchmark:1000 projections,elapsed=%s,DBconnections=1; NOT real API/RPS/stop proof", elapsed)
}
func TestRecoveryWorkerSQLBudgetFairnessOriginalDueAndNoMoneyReplay(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := context.Background()
	p, err := NewTransitionProcessor(f.a)
	require.NoError(t, err)
	p.clock = func(context.Context, *sql.Tx) (time.Time, error) { return *f.now, nil }
	policy := RecoveryPolicy{Batch: 1, MaxBatches: 3, Timeout: time.Minute, AttemptTimeout: time.Second}
	deny, err := NewRecoveryWorker(p, f.q, "fixture-recovery-worker", policy, func(context.Context, string) error { return ErrVPNUnavailable })
	require.NoError(t, err)
	_, err = deny.Run(ctx)
	require.ErrorIs(t, err, actor.ErrForbidden)
	result, err := deny.Run(recoveryWorkerContext())
	require.ErrorIs(t, err, ErrRecoveryPending)
	require.Equal(t, 2, result.Deferred)
	require.Zero(t, f.driver.writes, "denied RPS/capacity never calls driver")
	worker, err := NewRecoveryWorker(p, f.q, "fixture-recovery-worker", policy, func(context.Context, string) error { return nil })
	require.NoError(t, err)
	for i := 0; i < 4; i++ {
		result, err = worker.Run(recoveryWorkerContext())
		if err == nil {
			break
		}
		require.True(t, errors.Is(err, ErrRecoveryPending))
	}
	require.NoError(t, err)
	var money int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&money))
	require.Equal(t, 1, money)
}
