package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/google/uuid"
)

// MarkRestoredQuotaUnknown is a restrictive offline recovery step. An absent or
// untrusted independent Panel counter baseline must not be called recovered
// usage. Keep the snapshot ledger untouched, require resolution and leave the
// global hold active. This is neither a terminal native disable receipt nor a
// way to settle lost traffic against a later paid source. No public route exists.
func (s *RestoreSessionReader) MarkRestoredQuotaUnknown(ctx context.Context, epoch, owner, reference string) error {
	if s == nil || s.db == nil || !validCatalogID(epoch) || !validCatalogID(owner) || !safeEvidenceRef.MatchString(reference) {
		return ErrQuotaBarrier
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
	var completed sql.NullTime
	if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold,restore_completed_at FROM security_recovery_state WHERE singleton FOR UPDATE`).Scan(&current, &held, &completed); err != nil {
		return err
	}
	if current != epoch || !held || completed.Valid {
		return ErrQuotaBarrier
	}
	var found string
	if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, owner).Scan(&found); err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, `SELECT user_id FROM bypass_accounts WHERE user_id=$1 FOR UPDATE`, owner).Scan(&found); err != nil {
		return err
	}
	caseID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:restore-quota-case:"+epoch+":"+owner))
	var existing []byte
	err = tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1 AND action='quota_resolution'`, caseID).Scan(&existing)
	if err == nil {
		var previous struct {
			Reference string `json:"reference"`
		}
		if json.Unmarshal(existing, &previous) != nil || previous.Reference != reference {
			return ErrQuotaBarrier
		}
	} else if err == sql.ErrNoRows {
		raw, _ := json.Marshal(map[string]string{"code": "restored_counter_baseline_unverified", "restore_epoch": epoch, "reference": reference})
		_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'offline-owner','restored_counter_baseline_unverified','quota_resolution',$2)`, caseID, string(raw))
		if err != nil {
			return err
		}
	} else {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE bypass_accounts SET applied_state='unknown',revision=revision+1 WHERE user_id=$1 AND applied_state<>'unknown'`, owner)
	if err != nil {
		return err
	}
	return tx.Commit()
}
