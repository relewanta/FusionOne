package v1candidate

import (
	"context"
	"database/sql"
	"time"

	"remnawave-fusion/internal/auth"
)

// RestoreSessionReader reads current primary SQL state on every request. It
// never treats a restored cache or a token's own epoch as current authority.
type RestoreSessionReader struct {
	db   *sql.DB
	skew time.Duration
}

func NewRestoreSessionReader(db *sql.DB, verifiedSkew *time.Duration) (*RestoreSessionReader, error) {
	if db == nil || verifiedSkew == nil || *verifiedSkew < 0 {
		return nil, auth.ErrRestoreSession
	}
	return &RestoreSessionReader{db: db, skew: *verifiedSkew}, nil
}
func (s *RestoreSessionReader) ReadSessionPolicy(ctx context.Context) (auth.RestoreSessionPolicy, error) {
	var p auth.RestoreSessionPolicy
	if s == nil || s.db == nil {
		return p, auth.ErrRestoreSession
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var completed sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold,restore_completed_at FROM security_recovery_state WHERE singleton`).Scan(&p.Epoch, &p.Hold, &completed)
	if err != nil || !validCatalogID(p.Epoch) {
		return auth.RestoreSessionPolicy{}, auth.ErrRestoreSession
	}
	if completed.Valid {
		p.CompletedAt = completed.Time.UTC()
	}
	p.ClockSkewKnown = true
	p.AllowedClockSkew = s.skew
	return p, nil
}

// WithCurrentEpoch holds the same policy lock shared until the callback has
// finished. EnterRecovery/BeginRestore take it exclusive. Acquire uses caller
// cancellation; after acquisition a canceled context must not asynchronously
// release the fence while an in-flight callback is still returning from SQL.
// The callback MUST use bound context, and must not acquire an exclusive policy
// lock. This is a read-only fence; external restrictive intent proof is separate.
func (s *RestoreSessionReader) WithCurrentEpoch(ctx context.Context, epoch string, now time.Time, apply func(context.Context) error) (err error) {
	if s == nil || s.db == nil || apply == nil {
		return auth.ErrRestoreSession
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return auth.ErrRestoreSession
	}
	defer conn.Close()
	tx, err := conn.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return auth.ErrRestoreSession
	}
	defer func() {
		e := tx.Rollback()
		if e != nil && err == nil {
			err = auth.ErrRestoreSession
		}
	}()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('fusion:inbound-policy',0))`); err != nil {
		return auth.ErrRestoreSession
	}
	var p auth.RestoreSessionPolicy
	var completed sql.NullTime
	if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold,restore_completed_at FROM security_recovery_state WHERE singleton`).Scan(&p.Epoch, &p.Hold, &completed); err != nil {
		return auth.ErrRestoreSession
	}
	if completed.Valid {
		p.CompletedAt = completed.Time.UTC()
	}
	p.ClockSkewKnown = true
	p.AllowedClockSkew = s.skew
	if p.Available(now) != nil || p.Epoch != epoch {
		return auth.ErrRestoreSession
	}
	return apply(ctx)
}
