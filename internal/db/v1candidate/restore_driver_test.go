package v1candidate

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"testing"
	"time"
)

type restoreBlockingDriver struct {
	*queueFixtureDriver
	entered, release chan struct{}
}

func (d *restoreBlockingDriver) Write(ctx context.Context, s VPNWriteScope) (VPNCompletion, error) {
	close(d.entered)
	<-d.release
	return d.queueFixtureDriver.Write(ctx, s)
}
func TestRestoreNativeSQLFenceClaimToCallbackAndQueueCompletion(t *testing.T) {
	f := newQueueFixture(t, true)
	skew := time.Second
	reader, err := NewRestoreSessionReader(f.a.db, &skew)
	require.NoError(t, err)
	driver, err := NewRestoreVPNDriver(reader, f.driver, func() time.Time { return *f.now })
	require.NoError(t, err)
	f.q.driver = driver
	require.True(t, f.q.UsesRestoreReader(reader))
	other, err := NewRestoreSessionReader(f.a.db, &skew)
	require.NoError(t, err)
	require.False(t, f.q.UsesRestoreReader(other))
	scope, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	// Restore after claim, before the callback. Neither Write nor Resolve may
	// reach the underlying transport with the previously accepted scope.
	next := uuid.NewString()
	exec(t, f.a.db, `UPDATE security_recovery_state SET restore_epoch=$1,recovery_hold=true WHERE singleton`, next)
	_, err = driver.Write(t.Context(), scope)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	_, err = driver.Resolve(t.Context(), scope)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	require.Zero(t, f.driver.writes)
	require.Zero(t, f.driver.resolves)
	require.ErrorIs(t, driver.Ready(t.Context()), auth.ErrRestoreSession)
	exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=false WHERE singleton`)
	_, err = driver.Write(t.Context(), scope)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	// Current callback still delegates completion verification and preserves
	// actual queue completion semantics. Use the independent unclaimed identity.
	applied, err := f.q.RunOnce(t.Context(), f.bypass)
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, 1, f.driver.writes)
}
func TestRestoreNativeSQLFenceCanceledInflightBlocksRecovery(t *testing.T) {
	f := newQueueFixture(t, true)
	skew := time.Second
	reader, err := NewRestoreSessionReader(f.a.db, &skew)
	require.NoError(t, err)
	scope, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	blocked := &restoreBlockingDriver{queueFixtureDriver: f.driver, entered: make(chan struct{}), release: make(chan struct{})}
	driver, err := NewRestoreVPNDriver(reader, blocked, func() time.Time { return *f.now })
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, e := driver.Write(ctx, scope); result <- e }()
	<-blocked.entered
	cancel()
	// An ignored cancellation cannot unlock the in-flight native callback.
	attempt, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	tx, err := f.a.db.BeginTx(attempt, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(attempt, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:inbound-policy',0))`)
	require.Error(t, err)
	_ = tx.Rollback()
	close(blocked.release)
	require.NoError(t, <-result)
	tx, err = f.a.db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(t.Context(), `SELECT pg_advisory_xact_lock(hashtextextended('fusion:inbound-policy',0))`)
	require.NoError(t, err)
	require.NoError(t, tx.Rollback())
}

func TestRestoreNativeSQLAssemblyRejectsDifferentPrimaryAndNestedDriver(t *testing.T) {
	f := newQueueFixture(t, true)
	skew := time.Second
	reader, err := NewRestoreSessionReader(f.a.db, &skew)
	require.NoError(t, err)
	driver, err := NewRestoreVPNDriver(reader, f.driver, func() time.Time { return *f.now })
	require.NoError(t, err)
	_, err = NewRestoreVPNDriver(reader, driver, func() time.Time { return *f.now })
	require.ErrorIs(t, err, auth.ErrRestoreSession, "nested fences consume extra pool slots and cannot establish one authority")
	var missing *queueFixtureDriver
	_, err = NewRestoreVPNDriver(reader, missing, func() time.Time { return *f.now })
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	_, err = NewRestoreVPNDriver(&RestoreSessionReader{}, f.driver, func() time.Time { return *f.now })
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	// A separate allocator is not yet bound; constructor validation must happen
	// before activation is installed, so a rejected profile remains usable.
	allocator := *f.a
	allocator.activation = nil
	otherDB, _, _, _, _ := draftFixture(t)
	unrelated, err := NewRestoreSessionReader(otherDB, &skew)
	require.NoError(t, err)
	mismatched, err := NewRestoreVPNDriver(unrelated, f.driver, func() time.Time { return *f.now })
	require.NoError(t, err)
	q, err := NewVPNQueue(t.Context(), &allocator, f.q.policy, mismatched)
	require.ErrorIs(t, err, ErrVPNUnavailable)
	require.Nil(t, q)
	require.Nil(t, allocator.activation)
	q, err = NewVPNQueue(t.Context(), &allocator, f.q.policy, driver)
	require.NoError(t, err)
	require.True(t, q.UsesRestoreReader(reader))
	require.False(t, q.UsesRestoreReader(unrelated))
	bad := *q
	bad.periods = &PeriodAllocator{db: otherDB}
	require.False(t, bad.UsesRestoreReader(reader), "matching reader pointer cannot hide an unrelated policy lock/database")
}
