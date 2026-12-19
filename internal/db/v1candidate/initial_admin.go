package v1candidate

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/auth"
)

// InitialAdminSessions is only bound to the first-owner HTTP setup allowlist.
// Its derived epoch cannot be used by ordinary ingress, even after a hold ends.
// It never changes security_recovery_state or authorizes user/VPN/payment routes.
type InitialAdminSessions struct{ reader *RestoreSessionReader }

func (s *RestoreSessionReader) InitialAdminSessions() *InitialAdminSessions {
	return &InitialAdminSessions{reader: s}
}

func (s *InitialAdminSessions) read(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (auth.RestoreSessionPolicy, error) {
	var epoch string
	var created time.Time
	err := q.QueryRowContext(ctx, `SELECT s.restore_epoch,a.created_at FROM security_recovery_state s CROSS JOIN admin_users a
 WHERE s.singleton AND s.recovery_hold AND s.restore_completed_at IS NULL AND s.revision=1 AND a.role='admin'
 AND (SELECT count(*) FROM admin_users)=1
 AND (SELECT count(*) FROM admin_audit WHERE action='owner_bootstrap')=1
 AND (SELECT count(*) FROM admin_audit WHERE action='sales_recovery_hold')=1
 AND EXISTS(SELECT 1 FROM admin_audit WHERE action='sales_recovery_hold' AND reason='restore_closed' AND safe_diff->>'restore_epoch'=s.restore_epoch::text)
 AND (SELECT count(*)=4 AND bool_and(mode='recovery_hold') FROM sales_policy)
 AND NOT EXISTS(SELECT 1 FROM users) AND NOT EXISTS(SELECT 1 FROM orders)
 AND NOT EXISTS(SELECT 1 FROM payment_attempts) AND NOT EXISTS(SELECT 1 FROM financial_events)
 AND NOT EXISTS(SELECT 1 FROM access_periods) AND NOT EXISTS(SELECT 1 FROM remote_identities)
 AND NOT EXISTS(SELECT 1 FROM vpn_projection)`).Scan(&epoch, &created)
	if err != nil || !validCatalogID(epoch) || s.reader == nil {
		return auth.RestoreSessionPolicy{}, auth.ErrRestoreSession
	}
	return auth.RestoreSessionPolicy{Epoch: uuid.NewSHA1(uuid.NameSpaceOID, []byte("fusion:first-owner-setup:"+epoch)).String(), CompletedAt: created.UTC(), ClockSkewKnown: true, AllowedClockSkew: s.reader.skew}, nil
}
func (s *InitialAdminSessions) ReadSessionPolicy(ctx context.Context) (auth.RestoreSessionPolicy, error) {
	if s == nil || s.reader == nil || s.reader.db == nil {
		return auth.RestoreSessionPolicy{}, auth.ErrRestoreSession
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return s.read(ctx, s.reader.db)
}
func (s *InitialAdminSessions) WithCurrentEpoch(ctx context.Context, epoch string, now time.Time, apply func(context.Context) error) (err error) {
	if s == nil || s.reader == nil || s.reader.db == nil || apply == nil {
		return auth.ErrRestoreSession
	}
	conn, err := s.reader.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && err == nil {
			err = auth.ErrRestoreSession
		}
	}()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('fusion:inbound-policy',0))`); err != nil {
		return err
	}
	p, err := s.read(ctx, tx)
	if err != nil || p.Available(now) != nil || p.Epoch != epoch {
		return auth.ErrRestoreSession
	}
	// The shared recovery fence remains held across the existing command callback.
	// Rollback releases the read fence; all mutations belong to the existing service.
	return apply(ctx)
}
