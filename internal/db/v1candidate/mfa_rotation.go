package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/google/uuid"
)

// RewrapCanonicalMFA is offline maintenance, called only after the maintenance
// command authenticates/decrypts the old envelope and prepares its replacement.
// It preserves enrollment/counter and recovery state. No retry after a stale CAS.
func RewrapCanonicalMFA(ctx context.Context, db *sql.DB, admin int, expected, replacement string) (bool, error) {
	if admin <= 0 || expected == "" || replacement == "" || expected == replacement {
		return false, errors.New("mfa_rotation_invalid")
	}
	if err := Verify(ctx, db, Fingerprint()); err != nil {
		return false, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var locked int
	if err = tx.QueryRowContext(ctx, `SELECT id FROM admin_users WHERE id=$1 FOR UPDATE`, admin).Scan(&locked); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE admin_mfa SET secret=$3 WHERE admin_id=$1 AND secret=$2`, admin, expected, replacement)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 1 {
		return false, err
	}
	// Static metadata plus subject ID, never keys, ciphertext, password or OTP.
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'offline-owner','mfa_key_rotation','mfa_key_rewrapped',jsonb_build_object('admin_id',$2::text))`, uuid.NewString(), strconv.Itoa(admin))
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// ResetOwnerMFAForLocalRecovery is the canonical R1 transaction used by the
// server-local recovery CLI. Only an active Owner factor can be removed; all
// prior sessions are barred and static audit data is appended atomically.
func ResetOwnerMFAForLocalRecovery(ctx context.Context, db *sql.DB, login, serviceLogin string) error {
	if db == nil || login == "" || login == serviceLogin {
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
	var admin int
	var role string
	if err = tx.QueryRowContext(ctx, `SELECT id,role FROM admin_users WHERE login=$1 FOR UPDATE`, login).Scan(&admin, &role); err != nil {
		return errors.New("owner_mfa_recovery_target_unavailable")
	}
	if role != "admin" {
		return errors.New("owner_mfa_recovery_requires_owner")
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM admin_mfa WHERE admin_id=$1 AND enabled`, admin)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 1 {
		if err != nil {
			return err
		}
		return errors.New("owner_mfa_recovery_enabled_factor_required")
	}
	id := uuid.NewString()
	if _, err = tx.ExecContext(ctx, `INSERT INTO session_barriers(kind,subject,not_before) VALUES('admin',$1,clock_timestamp()) ON CONFLICT(kind,subject) DO UPDATE SET not_before=GREATEST(session_barriers.not_before,EXCLUDED.not_before)`, strconv.Itoa(admin)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'offline-owner','approved_local_mfa_recovery','owner_mfa_reset',jsonb_build_object('admin_id',$2::text),clock_timestamp())`, id, strconv.Itoa(admin)); err != nil {
		return err
	}
	return tx.Commit()
}
