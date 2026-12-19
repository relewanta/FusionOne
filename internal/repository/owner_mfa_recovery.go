package repository

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
	"strconv"
)

// TakeOwnerMFARecoveryAttempt burns an attempt even for an incorrect login.
func (r *Repository) TakeOwnerMFARecoveryAttempt(ctx context.Context, tokenHash, login string) (int, string, bool, error) {
	tx, err := r.conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", false, err
	}
	defer tx.Rollback()
	var id, attempts int
	var stage sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT r.admin_id,r.password_attempts,r.stage_hash FROM owner_mfa_recovery r JOIN security_recovery_state s ON s.singleton AND s.restore_epoch=r.restore_epoch AND NOT s.recovery_hold WHERE r.token_hash=$1 AND r.expires_at>clock_timestamp() FOR UPDATE OF r`, tokenHash).Scan(&id, &attempts, &stage)
	if err == sql.ErrNoRows {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	if stage.Valid || attempts >= 5 {
		return 0, "", false, nil
	}
	if _, err = tx.ExecContext(ctx, `UPDATE owner_mfa_recovery SET password_attempts=password_attempts+1 WHERE admin_id=$1`, id); err != nil {
		return 0, "", false, err
	}
	var storedLogin, role, passwordHash string
	err = tx.QueryRowContext(ctx, `SELECT login,role,password_hash FROM admin_users WHERE id=$1`, id).Scan(&storedLogin, &role, &passwordHash)
	if err == sql.ErrNoRows {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	if err = tx.Commit(); err != nil {
		return 0, "", false, err
	}
	if role != "admin" || login != storedLogin {
		return 0, "", false, nil
	}
	return id, passwordHash, true, nil
}

func (r *Repository) BeginOwnerMFARecoveryStage(ctx context.Context, id int, tokenHash, stageHash, encrypted string) (bool, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE owner_mfa_recovery r SET stage_hash=$3,encrypted_secret=$4 WHERE r.admin_id=$1 AND r.token_hash=$2 AND r.expires_at>clock_timestamp() AND r.stage_hash IS NULL AND r.password_attempts BETWEEN 1 AND 5 AND EXISTS(SELECT 1 FROM security_recovery_state s WHERE s.singleton AND s.restore_epoch=r.restore_epoch AND NOT s.recovery_hold)`, id, tokenHash, stageHash, encrypted)
	return changedOne(result, err)
}

func (r *Repository) OwnerMFARecoveryStage(ctx context.Context, stageHash string) (int, string, bool, error) {
	var id int
	var encrypted string
	err := r.db.QueryRowContext(ctx, `SELECT r.admin_id,r.encrypted_secret FROM owner_mfa_recovery r JOIN security_recovery_state s ON s.singleton AND s.restore_epoch=r.restore_epoch AND NOT s.recovery_hold WHERE r.stage_hash=$1 AND r.expires_at>clock_timestamp() AND r.code_attempts<10`, stageHash).Scan(&id, &encrypted)
	if err == sql.ErrNoRows {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	return id, encrypted, true, nil
}

func (r *Repository) FailOwnerMFARecoveryCode(ctx context.Context, stageHash string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE owner_mfa_recovery r SET code_attempts=code_attempts+1 WHERE r.stage_hash=$1 AND r.expires_at>clock_timestamp() AND r.code_attempts<10 AND EXISTS(SELECT 1 FROM security_recovery_state s WHERE s.singleton AND s.restore_epoch=r.restore_epoch AND NOT s.recovery_hold)`, stageHash)
	return err
}

// CompleteOwnerMFARecovery consumes the recovery capability atomically and
// does not create an authenticated session.
func (r *Repository) CompleteOwnerMFARecovery(ctx context.Context, id int, stageHash, encrypted string, counter int64) (bool, error) {
	completed := false
	err := r.WithTx(ctx, func(tx *Repository) error {
		var locked, attempts int
		var current string
		var recoveryEpoch string
		var valid bool
		var epoch string
		var held bool
		if err := tx.db.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton FOR SHARE`).Scan(&epoch, &held); err != nil {
			return err
		}
		if held {
			return nil
		}
		err := tx.db.QueryRowContext(ctx, `SELECT admin_id,encrypted_secret,code_attempts,restore_epoch,(expires_at>clock_timestamp()) FROM owner_mfa_recovery WHERE stage_hash=$1 FOR UPDATE`, stageHash).Scan(&locked, &current, &attempts, &recoveryEpoch, &valid)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if locked != id || current != encrypted || attempts >= 10 || !valid || recoveryEpoch != epoch {
			return nil
		}
		if err = tx.db.QueryRowContext(ctx, `SELECT id FROM admin_users WHERE id=$1 AND role='admin' FOR UPDATE`, id).Scan(&locked); err != nil {
			return err
		}
		result, err := tx.db.ExecContext(ctx, `INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,true,$3) ON CONFLICT(admin_id) DO UPDATE SET secret=EXCLUDED.secret,enabled=true,last_counter=EXCLUDED.last_counter WHERE NOT admin_mfa.enabled`, id, encrypted, counter)
		ok, err := changedOne(result, err)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		if _, err = tx.db.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'offline-owner','owner_mfa_recovery_completed','owner_mfa_recovery_completed',jsonb_build_object('admin_id',$2::text),clock_timestamp())`, uuid.NewString(), strconv.Itoa(id)); err != nil {
			return err
		}
		if _, err = tx.db.ExecContext(ctx, `DELETE FROM owner_mfa_recovery WHERE admin_id=$1`, id); err != nil {
			return err
		}
		completed = true
		return nil
	})
	return completed, err
}
