package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/google/uuid"
)

// IssueOwnerMFARecovery resets the old factor, revokes every existing session,
// and stores only a token hash. The caller prints the raw token after commit.
func IssueOwnerMFARecovery(ctx context.Context, db *sql.DB, login, tokenHash, restoreEpoch string) error {
	if login == "" || len(tokenHash) != 64 || !validCatalogID(restoreEpoch) {
		return errors.New("owner_mfa_recovery_target_invalid")
	}
	if err := Verify(ctx, db, Fingerprint()); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var currentEpoch string
	var held bool
	if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton FOR SHARE`).Scan(&currentEpoch, &held); err != nil || held || currentEpoch != restoreEpoch {
		return errors.New("owner_mfa_recovery_policy_changed")
	}
	// Recovery-row first is the same lock order used by public token exchanges.
	if _, err = tx.ExecContext(ctx, `DELETE FROM owner_mfa_recovery r USING admin_users a WHERE r.admin_id=a.id AND a.login=$1`, login); err != nil {
		return err
	}
	var admin int
	var role string
	if err = tx.QueryRowContext(ctx, `SELECT id,role FROM admin_users WHERE login=$1 FOR UPDATE`, login).Scan(&admin, &role); err != nil {
		return errors.New("owner_mfa_recovery_target_unavailable")
	}
	if role != "admin" {
		return errors.New("owner_mfa_recovery_requires_owner")
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM admin_mfa WHERE admin_id=$1`, admin); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO session_barriers(kind,subject,not_before) VALUES('admin',$1,clock_timestamp()) ON CONFLICT(kind,subject) DO UPDATE SET not_before=GREATEST(session_barriers.not_before,EXCLUDED.not_before)`, strconv.Itoa(admin)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO owner_mfa_recovery(admin_id,token_hash,restore_epoch,expires_at) VALUES($1,$2,$3,clock_timestamp()+interval '10 minutes')`, admin, tokenHash, restoreEpoch); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'offline-owner','approved_short_lived_owner_mfa_recovery','owner_mfa_recovery_issued',jsonb_build_object('admin_id',$2::text),clock_timestamp())`, uuid.NewString(), strconv.Itoa(admin)); err != nil {
		return err
	}
	return tx.Commit()
}
