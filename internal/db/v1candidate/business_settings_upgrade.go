package v1candidate

import (
	"context"
	"database/sql"
	"errors"
)

// UpgradeBusinessSettings widens the settings allowlist on the exact previous
// R1 schema. It does not initialize settings, modify sales or release recovery.
func UpgradeBusinessSettings(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := salesWriteLock(ctx, tx); err != nil {
		return err
	}
	var safe, owner bool
	err = tx.QueryRowContext(ctx, `SELECT
 (SELECT count(*)=4 AND bool_and(mode IN ('paused','recovery_hold')) FROM sales_policy),
 has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE')
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname='public' AND c.relname='settings'`).Scan(&safe, &owner)
	if err != nil || !safe || !owner {
		return errors.New("paused_owned_primary_required")
	}
	var source, stored string
	if err := tx.QueryRowContext(ctx, `SELECT source_hash,catalog_hash FROM schema_fingerprint WHERE singleton AND schema_version=1 FOR UPDATE`).Scan(&source, &stored); err != nil {
		return err
	}
	actual, err := catalogHash(ctx, tx)
	if err != nil || actual != stored {
		return errors.New("schema_catalog_drift")
	}
	if source == Fingerprint() {
		return tx.Commit()
	}
	if source != preBusinessSettingsFingerprint() {
		return errors.New("exact_previous_business_settings_schema_required")
	}
	if _, err := tx.ExecContext(ctx, businessSettingsSQL); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, activePaymentAttemptFenceSQL); err != nil {
		return err
	}
	actual, err = catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton AND schema_version=1`, Fingerprint(), actual); err != nil {
		return err
	}
	return tx.Commit()
}
