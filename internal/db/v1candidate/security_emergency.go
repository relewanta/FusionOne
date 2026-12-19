package v1candidate

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/recovery"
)

// EmergencySecurity is a local deny, never recovery-protected external proof.
// Keep the current epoch; only offline BeginRestore may rotate it. Called after
// the sensitive command's local transaction releases incompatible locks.
func (s *RestoreSessionReader) EmergencySecurity(ctx context.Context, intent recovery.SecurityIntent, reason string) error {
	if s == nil || s.db == nil || (reason != "pending_external_protection" && reason != "uncertain_local_commit") {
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
	result, err := tx.ExecContext(ctx, `UPDATE security_recovery_state SET recovery_hold=true,restore_completed_at=NULL,revision=revision+1 WHERE singleton`)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return auth.ErrRestoreSession
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sales_policy(scope,mode,revision,actor,reason,changed_at) SELECT scope,'recovery_hold',1,'system',$1,clock_timestamp() FROM unnest(ARRAY['all','ordinary_period','device_extension','bypass_pack']) scope ON CONFLICT(scope) DO UPDATE SET mode='recovery_hold',revision=sales_policy.revision+1,actor='system',reason=EXCLUDED.reason,changed_at=EXCLUDED.changed_at`, reason)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]string{"operation_id": intent.OperationID, "protection": "pending"})
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'system',$2,'security_emergency_hold',$3,clock_timestamp())`, uuid.NewString(), reason, string(raw))
	if err != nil {
		return err
	}
	return tx.Commit()
}
