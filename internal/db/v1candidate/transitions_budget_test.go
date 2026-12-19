package v1candidate

import (
	"context"
	"database/sql"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type parallelAdvanceDriver struct {
	now    *time.Time
	active atomic.Int32
	peak   atomic.Int32
	once   sync.Once
	two    chan struct{}
}

func (*parallelAdvanceDriver) Ready(context.Context) error { return nil }
func (d *parallelAdvanceDriver) Write(_ context.Context, s VPNWriteScope) (VPNCompletion, error) {
	n := d.active.Add(1)
	for peak := d.peak.Load(); n > peak && !d.peak.CompareAndSwap(peak, n); peak = d.peak.Load() {
	}
	if n >= 2 {
		d.once.Do(func() { close(d.two) })
	}
	wait, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	select {
	case <-d.two:
	case <-wait.Done():
		return VPNCompletion{}, wait.Err()
	}
	d.active.Add(-1)
	return VPNCompletion{RegistryRevision: s.Desired.RegistryRevision, RegistryHash: s.Desired.RegistryHash, ReadbackKnown: true, Kind: "parallel_fixture", Reference: "parallel_" + s.AttemptID, TerminalAt: *d.now, ObservedAt: *d.now, Observed: s.Desired.Native}, nil
}
func (*parallelAdvanceDriver) Resolve(context.Context, VPNWriteScope) (VPNCompletion, error) {
	return VPNCompletion{}, ErrVPNUnavailable
}
func (*parallelAdvanceDriver) VerifyCompletion(s VPNWriteScope, c VPNCompletion) error {
	if c.Kind != "parallel_fixture" || c.Reference != "parallel_"+s.AttemptID {
		return ErrVPNTerminal
	}
	return nil
}

func TestTransitionAdvanceDispatchesWithBoundedConcurrency(t *testing.T) {
	require.Equal(t, 32, maxNativeDispatchConcurrency, "native catch-up concurrency has a fixed bound")
	f := newQueueFixture(t, true)
	for _, identity := range []string{f.ordinary, f.bypass} {
		_, err := f.q.RunOnce(t.Context(), identity)
		require.NoError(t, err)
	}
	p := transitionFixture(t, f.a, f.now)
	var end time.Time
	require.NoError(t, f.a.db.QueryRow(`SELECT ends_at FROM access_periods WHERE user_id=$1`, f.c.OwnerID).Scan(&end))
	*f.now = end.Add(time.Second)
	driver := &parallelAdvanceDriver{now: f.now, two: make(chan struct{})}
	f.q.driver = driver
	require.NoError(t, p.Advance(t.Context(), f.q, 50, 4))
	require.GreaterOrEqual(t, driver.peak.Load(), int32(2), "distinct identities are dispatched concurrently")
	var terminal int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM vpn_projection WHERE phase='terminal' AND desired_generation=applied_generation`).Scan(&terminal))
	require.Equal(t, 2, terminal)
}

type budgetFixtureDriver struct{ *queueFixtureDriver }

func (budgetFixtureDriver) DispatchBudget() time.Duration { return time.Hour }

func TestTransitionSQLBudgetDefersNativeWithoutCreatingAttempt(t *testing.T) {
	f := newQueueFixture(t, true)
	for _, identity := range []string{f.ordinary, f.bypass} {
		ok, err := f.q.RunOnce(t.Context(), identity)
		require.NoError(t, err)
		require.True(t, ok)
	}
	var end time.Time
	var before int
	require.NoError(t, f.a.db.QueryRow(`SELECT max(ends_at) FROM access_periods WHERE user_id=$1`, f.c.OwnerID).Scan(&end))
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM vpn_write_attempts`).Scan(&before))
	skew := time.Second
	reader, err := NewRestoreSessionReader(f.a.db, &skew)
	require.NoError(t, err)
	f.q.driver, err = NewRestoreVPNDriver(reader, budgetFixtureDriver{f.driver}, func() time.Time { return *f.now })
	require.NoError(t, err)
	p := transitionFixture(t, f.a, f.now)
	*f.now = end.Add(time.Second)
	short, stop := context.WithTimeout(t.Context(), 2*time.Second)
	require.NoError(t, p.Advance(short, f.q, 50, 4))
	stop()
	var due sql.NullTime
	var devices, attempts, unknown, pending int
	require.NoError(t, f.a.db.QueryRow(`SELECT next_transition_at,devices FROM account_entitlement_projection WHERE user_id=$1`, f.c.OwnerID).Scan(&due, &devices))
	require.False(t, due.Valid)
	require.Zero(t, devices, "PG boundary commits even without native dispatch budget")
	require.NoError(t, f.a.db.QueryRow(`SELECT (SELECT count(*) FROM vpn_write_attempts),(SELECT count(*) FROM vpn_projection WHERE phase='unknown'),(SELECT count(*) FROM vpn_projection WHERE desired_generation>applied_generation)`).Scan(&attempts, &unknown, &pending))
	require.Equal(t, before, attempts, "no attempt is minted when the call cannot fit")
	require.Zero(t, unknown)
	require.Equal(t, 2, pending)
	require.NoError(t, p.Advance(context.Background(), f.q, 50, 4))
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM vpn_projection WHERE phase='terminal' AND applied_generation=desired_generation`).Scan(&pending))
	require.Equal(t, 2, pending)
	var grants, money int
	require.NoError(t, f.a.db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events)`).Scan(&grants, &money))
	require.Equal(t, 1, grants)
	require.Equal(t, 1, money)
}
