package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
)

// UpgradeFreshSupport is an explicit offline command for a pristine, held first
// installation. It never clears a hold or migrates an occupied installation.
func UpgradeFreshSupport(ctx context.Context, db *sql.DB) error {
	return upgradeSupport(ctx, db, true)
}

func upgradeSupport(ctx context.Context, db *sql.DB, fresh bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7008001)`); err != nil {
		return err
	}
	var name string
	var held, unfinished bool
	if err = tx.QueryRowContext(ctx, `SELECT current_database(),recovery_hold,restore_completed_at IS NULL FROM security_recovery_state WHERE singleton FOR UPDATE`).Scan(&name, &held, &unfinished); err != nil {
		return err
	}
	if (!fresh && !strings.HasPrefix(name, "fusion_r1_test_")) || !held || !unfinished {
		return errors.New("held_test_primary_required")
	}
	var source, stored string
	if err = tx.QueryRowContext(ctx, `SELECT source_hash,catalog_hash FROM schema_fingerprint WHERE singleton AND schema_version=1 FOR UPDATE`).Scan(&source, &stored); err != nil {
		return err
	}
	actual, err := catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if actual != stored {
		return errors.New("schema_catalog_drift")
	}
	if source == Fingerprint() {
		return tx.Commit()
	}

	if fresh {
		// A held populated database is not a fresh install. Lock the affected roots
		// before the emptiness check so concurrent inserts cannot change that fact.
		if _, err = tx.ExecContext(ctx, `LOCK TABLE users,admin_users,orders,payment_attempts,financial_events,access_periods,remote_identities,vpn_projection IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		var empty, owner bool
		if err = tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM users) AND NOT EXISTS(SELECT 1 FROM admin_users) AND NOT EXISTS(SELECT 1 FROM orders) AND NOT EXISTS(SELECT 1 FROM payment_attempts) AND NOT EXISTS(SELECT 1 FROM financial_events) AND NOT EXISTS(SELECT 1 FROM access_periods) AND NOT EXISTS(SELECT 1 FROM remote_identities) AND NOT EXISTS(SELECT 1 FROM vpn_projection), has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE') FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relname='schema_fingerprint'`).Scan(&empty, &owner); err != nil {
			return err
		}
		if !empty || !owner {
			return errors.New("pristine_owned_held_primary_required")
		}
	}
	base := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL))
	text := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL))
	team := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL))
	templates := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL))
	switch source {
	case hex.EncodeToString(base[:]):
		if _, err = tx.ExecContext(ctx, supportSQL); err != nil {
			return err
		}
	case hex.EncodeToString(text[:]), hex.EncodeToString(team[:]), hex.EncodeToString(templates[:]):
		// Exact previous support catalogs; preserve messages/cursors/assignments.
	default:
		return errors.New("exact_original_schema_required")
	}
	if source != hex.EncodeToString(team[:]) && source != hex.EncodeToString(templates[:]) {
		if _, err = tx.ExecContext(ctx, supportTeamSQL); err != nil {
			return err
		}
	}
	if source != hex.EncodeToString(templates[:]) {
		if _, err = tx.ExecContext(ctx, supportTemplatesSQL); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, supportFilesSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, subscriptionSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, paymentTimingSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, refundTimingSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, callbackStatusesSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, financeSettingsSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, activationSourceSQL); err != nil {
		return err
	}
	if err = installGuideMedia(ctx, tx); err != nil {
		return err
	}
	actual, err = catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton AND schema_version=1`, Fingerprint(), actual); err != nil {
		return err
	}
	return tx.Commit()
}
