package v1candidate

import (
	"context"
	"encoding/json"
	"math"
	"regexp"

	"github.com/google/uuid"
	"remnawave-fusion/internal/auth"
)

var snapshotDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// CompleteSnapshotRestore is an explicit host/operator step AFTER an isolated
// restore check and BeginRestore. It accepts snapshot rollback, not protected
// recovery. It needs no external inventory/key custody and never opens sales or
// manufactures native terminal evidence. There is no HTTP or startup caller.
func (s *SalesStore) CompleteSnapshotRestore(ctx context.Context, epoch string, revision int64, snapshotHash string) error {
	if s == nil || s.db == nil || s.now == nil || !validCatalogID(epoch) || revision <= 0 || revision == math.MaxInt64 || !snapshotDigest.MatchString(snapshotHash) {
		return auth.ErrRestoreSession
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = salesWriteLock(ctx, tx); err != nil {
		return err
	}
	var current string
	var held bool
	var actual int64
	if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold,revision FROM security_recovery_state WHERE singleton FOR UPDATE`).Scan(&current, &held, &actual); err != nil || !held || current != epoch || revision != actual {
		return auth.ErrRestoreSession
	}
	var began, pending bool
	// An old BeginRestore audit alone cannot release a later emergency hold in
	// the same epoch. Only the fresh restore policy may be completed.
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE action='sales_recovery_hold' AND reason='restore_closed' AND safe_diff->>'restore_epoch'=$1) AND (SELECT count(*)=4 AND bool_and(mode='recovery_hold' AND reason='restore_closed') FROM sales_policy), EXISTS(SELECT 1 FROM vpn_write_attempts WHERE phase<>'terminal')`, epoch).Scan(&began, &pending); err != nil {
		return err
	}
	if !began || pending {
		return auth.ErrRestoreSession
	}
	now := s.now().UTC()
	if now.IsZero() {
		return auth.ErrRestoreSession
	}
	// A completed restore permits new login, but the owner must separately
	// reconcile financial/native facts before any sales policy can resume.
	_, err = tx.ExecContext(ctx, `UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1,revision=revision+1 WHERE singleton`, now)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE sales_policy SET mode='paused',revision=revision+1,actor='host-operator',reason='snapshot_restore_sales_paused',changed_at=$1 WHERE mode='recovery_hold'`, now)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]string{"restore_epoch": epoch, "snapshot_sha256": snapshotHash, "model": "ordinary_snapshot_restore", "post_snapshot_loss": "accepted"})
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'host-operator','owner_accepted_snapshot_loss','snapshot_restore_completed',$2,$3)`, uuid.NewString(), string(raw), now)
	if err != nil {
		return err
	}
	return tx.Commit()
}
