package v1candidate

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/recovery"
)

// HoldSecurityRecovery never installs a supplied epoch. BeginRestore must have
// generated the fresh epoch first; even mismatch leaves the current state held.
func (s *RestoreSessionReader) HoldSecurityRecovery(ctx context.Context, epoch string) error {
	if s == nil || s.db == nil {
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
	if err = tx.QueryRowContext(ctx, `UPDATE security_recovery_state SET recovery_hold=true,restore_completed_at=NULL,revision=revision+1 WHERE singleton RETURNING restore_epoch`).Scan(&current); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sales_policy(scope,mode,revision,actor,reason,changed_at) SELECT scope,'recovery_hold',1,'system','security_replay',clock_timestamp() FROM unnest(ARRAY['all','ordinary_period','device_extension','bypass_pack']) scope ON CONFLICT(scope) DO UPDATE SET mode='recovery_hold',revision=sales_policy.revision+1,actor='system',reason='security_replay',changed_at=EXCLUDED.changed_at`)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if current != epoch || !validCatalogID(epoch) {
		return auth.ErrRestoreSession
	}
	return nil
}
func (s *RestoreSessionReader) ReplayRestriction(ctx context.Context, epoch string, intent recovery.SecurityIntent) error {
	if s == nil || s.db == nil || intent.Validate() != nil {
		return recovery.ErrInvalid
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
	if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&current, &held); err != nil || !held || current != epoch {
		return auth.ErrRestoreSession
	}
	if intent.SubjectKind == "user" && intent.Kind == "ban" {
		if !validCatalogID(intent.SubjectID) {
			return recovery.ErrInvalid
		}
		_, err = tx.ExecContext(ctx, `UPDATE users SET access_state='banned',disabled_reason='security_replay',revision=GREATEST(revision,$2) WHERE id=$1`, intent.SubjectID, intent.Revision)
		if err != nil {
			return err
		}
	}
	if intent.SubjectKind == "remote_identity" {
		if !validCatalogID(intent.SubjectID) {
			return recovery.ErrInvalid
		}
		_, err = tx.ExecContext(ctx, `UPDATE remote_identities SET state='retired' WHERE id=$1 AND epoch<=$2`, intent.SubjectID, intent.RetiredEpoch)
		if err != nil {
			return err
		}
	}
	// Idempotent audit per epoch+operation; no private subject/reason/credentials.
	raw, _ := json.Marshal(map[string]string{"operation_id": intent.OperationID, "kind": intent.Kind})
	auditID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("security-replay:"+epoch+":"+intent.OperationID))
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'offline-owner','verified_restrictive_intent','security_replay',$2,clock_timestamp()) ON CONFLICT(id) DO NOTHING`, auditID, string(raw))
	if err != nil {
		return err
	}
	return tx.Commit()
}
