package repository

import (
	"context"
	"database/sql"
	"strconv"
	"time"
)

// EncryptedSecret is persistence data. Never serialize or log this record.
type AdminMFARecord struct {
	EncryptedSecret string
	Enabled         bool
}

func (r *Repository) AdminMFA(ctx context.Context, id int) (*AdminMFARecord, error) {
	var record AdminMFARecord
	err := r.db.QueryRowContext(ctx, `SELECT secret,enabled FROM admin_mfa WHERE admin_id=$1`, id).Scan(&record.EncryptedSecret, &record.Enabled)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &record, err
}

func (r *Repository) ConsumeMFACounter(ctx context.Context, id int, counter int64) (bool, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE admin_mfa SET last_counter=$2 WHERE admin_id=$1 AND last_counter<$2`, id, counter)
	return changedOne(result, err)
}

func (r *Repository) StorePendingMFA(ctx context.Context, id int, encrypted string) (bool, error) {
	result, err := r.db.ExecContext(ctx, `INSERT INTO admin_mfa(admin_id,secret) VALUES($1,$2) ON CONFLICT(admin_id) DO UPDATE SET secret=EXCLUDED.secret,last_counter=0 WHERE NOT admin_mfa.enabled`, id, encrypted)
	return changedOne(result, err)
}

func (r *Repository) EnablePendingMFA(ctx context.Context, id int, encrypted string, counter int64) (bool, error) {
	// A concurrent enrollment must not enable a different key than the one the
	// administrator just proved they possess.
	result, err := r.db.ExecContext(ctx, `UPDATE admin_mfa SET enabled=TRUE,last_counter=$2 WHERE admin_id=$1 AND NOT enabled AND secret=$3`, id, counter, encrypted)
	return changedOne(result, err)
}

func (r *Repository) DeleteAdminMFA(ctx context.Context, id int) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM admin_mfa WHERE admin_id=$1`, id)
	return err
}

func (r *Repository) ChangeAdminPasswordAndRevoke(ctx context.Context, id int, hash string) error {
	return r.ChangeAdminPasswordAndRevokeAt(ctx, id, hash, time.Time{})
}

func (r *Repository) ChangeAdminPasswordAndRevokeAt(ctx context.Context, id int, hash string, at time.Time) error {
	apply := func(tx *Repository) error {
		if _, err := tx.db.ExecContext(ctx, `UPDATE admin_users SET password_hash=$2 WHERE id=$1`, id, hash); err != nil {
			return err
		}
		return tx.RevokeAllSessionsAt(ctx, "admin", strconv.Itoa(id), at)
	}
	if _, ok := r.db.(*sql.Tx); ok {
		return apply(r)
	}
	return r.WithTx(ctx, apply)
}

func changedOne(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// RewrapAdminMFA is an offline maintenance CAS; it preserves enabled state and
// last_counter. A concurrently replaced enrollment must never be overwritten.
func (r *Repository) RewrapAdminMFA(ctx context.Context, id int, expected, replacement string) (bool, error) {
	changed := false
	err := r.WithTx(ctx, func(tx *Repository) error {
		// Same root-first order as interactive security commands.
		var locked int
		if err := tx.db.QueryRowContext(ctx, "SELECT id FROM admin_users WHERE id=$1 FOR UPDATE", id).Scan(&locked); err != nil {
			return err
		}
		result, err := tx.db.ExecContext(ctx, `UPDATE admin_mfa SET secret=$3 WHERE admin_id=$1 AND secret=$2`, id, expected, replacement)
		ok, err := changedOne(result, err)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		// Static action/reason metadata only: never ciphertext, key values or OTP.
		err = tx.WriteAdminAudit(ctx, AdminAuditEvent{ActorID: 0, ActorLogin: "offline-owner", Method: "OFFLINE", Path: "/maintenance/mfa/key-rewrap", SubjectID: strconv.Itoa(id), StatusCode: 200})
		if err == nil {
			changed = true
		}
		return err
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}

// InvalidatePendingMFAForRecovery is for the offline security phase after the
// current primary epoch has been held. It never removes an enabled factor.
func (r *Repository) InvalidatePendingMFAForRecovery(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM admin_mfa WHERE NOT enabled`)
	return err
}
