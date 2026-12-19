package v1candidate

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
)

func TestRestoreSessionSQLReadsCurrentStateAndDeniesOldCookies(t *testing.T) {
	db, _, _, _, now := draftFixture(t)
	skew := 2 * time.Second
	_, err := NewRestoreSessionReader(db, nil)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	negative := -time.Second
	_, err = NewRestoreSessionReader(db, &negative)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	reader, err := NewRestoreSessionReader(db, &skew)
	require.NoError(t, err)
	_, err = reader.ReadSessionPolicy(t.Context())
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	store, _, _ := fixtureSales(t, db, now)
	epoch, err := store.BeginRestore(t.Context())
	require.NoError(t, err)
	held, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.Equal(t, epoch, held.Epoch)
	require.ErrorIs(t, held.Available(*now), auth.ErrRestoreSession)
	// Only a fixture simulates trusted completion. There is no runtime hold-release API.
	completed := now.Add(-time.Minute)
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1 WHERE singleton`, completed)
	active, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.NoError(t, active.Available(*now))
	require.Equal(t, skew, active.AllowedClockSkew)
	key := "synthetic-current-restore-session-key"
	token, err := active.IssueUser(key, uuid.New(), "", *now, time.Hour)
	require.NoError(t, err)
	_, err = active.ValidateUser(token, key, *now)
	require.NoError(t, err)
	next, err := store.BeginRestore(t.Context())
	require.NoError(t, err)
	require.NotEqual(t, epoch, next)
	current, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.Equal(t, next, current.Epoch)
	require.True(t, current.Hold)
	_, err = current.ValidateUser(token, key, *now)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1 WHERE singleton`, completed)
	current, err = reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.NoError(t, current.Available(*now))
	_, err = current.ValidateUser(token, key, *now)
	require.ErrorIs(t, err, auth.ErrRestoreSession, "even trusted completion cannot revive previous epoch cookie")
	skew = -time.Hour
	current, err = reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.Equal(t, 2*time.Second, current.AllowedClockSkew, "constructor captured approved scalar, not mutable caller pointer")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = reader.ReadSessionPolicy(canceled)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
}

func TestRestoreSessionSQLFenceRetainsLockThroughCanceledCallback(t *testing.T) {
	db, _, _, _, now := draftFixture(t)
	seedOpenSalesFixture(t, db)
	_, err := db.Exec(`UPDATE security_recovery_state SET restore_completed_at=$1 WHERE singleton`, now.Add(-time.Minute))
	require.NoError(t, err)
	skew := time.Second
	reader, err := NewRestoreSessionReader(db, &skew)
	require.NoError(t, err)
	p, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	release := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- reader.WithCurrentEpoch(ctx, p.Epoch, *now, func(context.Context) error { close(entered); <-release; return ctx.Err() })
	}()
	<-entered
	cancel()
	// Independent SQL try-lock is deterministic: cancellation must not release
	// the shared transaction fence while a callback is still in flight.
	conn, err := db.Conn(t.Context())
	require.NoError(t, err)
	defer conn.Close()
	var acquired bool
	require.NoError(t, conn.QueryRowContext(t.Context(), `SELECT pg_try_advisory_lock(hashtextextended('fusion:inbound-policy',0))`).Scan(&acquired))
	require.False(t, acquired)
	close(release)
	require.ErrorIs(t, <-result, context.Canceled)
	require.NoError(t, conn.QueryRowContext(t.Context(), `SELECT pg_try_advisory_lock(hashtextextended('fusion:inbound-policy',0))`).Scan(&acquired))
	require.True(t, acquired)
	_, err = conn.ExecContext(t.Context(), `SELECT pg_advisory_unlock(hashtextextended('fusion:inbound-policy',0))`)
	require.NoError(t, err)
	called := false
	err = reader.WithCurrentEpoch(t.Context(), uuid.NewString(), *now, func(context.Context) error { called = true; return nil })
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	require.False(t, called)
}
