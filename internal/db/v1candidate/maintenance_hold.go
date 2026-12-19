package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/auth"
)

// ReleaseMaintenanceHold is a host-only, explicitly acknowledged transition
// for a diagnosed maintenance hold after a completed snapshot restore. It does
// not complete a restore or open any sales policy.
func (s *SalesStore) ReleaseMaintenanceHold(ctx context.Context, epoch string, revision int64, restoreAudit, evidence string) error {
	if s == nil || s.db == nil || s.now == nil || !validCatalogID(epoch) || !validCatalogID(restoreAudit) || revision <= 0 || revision == math.MaxInt64 || !safeEvidenceRef.MatchString(evidence) {
		return auth.ErrRestoreSession
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = salesWriteLock(ctx, tx); err != nil {
		return err
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	if now.IsZero() {
		return auth.ErrRestoreSession
	}
	var safe bool
	err = tx.QueryRowContext(ctx, `SELECT s.recovery_hold AND s.restore_epoch=$1::uuid AND s.revision=$2
 AND s.restore_completed_at IS NOT NULL AND s.restore_completed_at <= $4
 AND EXISTS (SELECT 1 FROM admin_audit a WHERE a.id=$3::uuid AND a.action='snapshot_restore_completed' AND a.safe_diff->>'restore_epoch'=s.restore_epoch::text AND a.occurred_at=s.restore_completed_at)
 AND (SELECT count(*)=4 AND bool_and(mode='paused' AND reason='snapshot_restore_sales_paused') FROM sales_policy)
 AND NOT EXISTS (SELECT 1 FROM admin_audit a WHERE a.occurred_at>=s.restore_completed_at AND a.action IN ('security_emergency_hold','security_replay'))
 AND NOT EXISTS (SELECT 1 FROM security_restrictions WHERE protection_state='pending')
 AND NOT EXISTS (SELECT 1 FROM vpn_write_attempts WHERE phase<>'terminal')
 AND NOT EXISTS (SELECT 1 FROM payment_attempts WHERE state IN ('creating','unknown'))
 FROM security_recovery_state s WHERE s.singleton FOR UPDATE`, epoch, revision, restoreAudit, now).Scan(&safe)
	if err != nil || !safe {
		return auth.ErrRestoreSession
	}
	// Advance the session cutoff so a session or Telegram assertion created
	// before the maintenance release cannot become valid again.
	if _, err = tx.ExecContext(ctx, `UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1,revision=revision+1 WHERE singleton`, now); err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]string{"restore_epoch": epoch, "restore_audit_id": restoreAudit, "evidence_ref": evidence})
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'host-operator','diagnosed_maintenance_hold','maintenance_hold_released',$2,$3)`, uuid.NewString(), string(raw), now); err != nil {
		return err
	}
	return tx.Commit()
}
