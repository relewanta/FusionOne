package v1candidate

import (
	"context"
	"database/sql"
	"errors"
)

// Explicit additive operator command. Requires exact source/catalog, schema
// ownership and recovery hold; preserves all existing data, epoch and hold.
// Startup never invokes this migration, including on an empty installation.
func UpgradeSubscriptionTokens(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7008001)`); err != nil {
		return err
	}
	var held, owner bool
	if err = tx.QueryRowContext(ctx, `SELECT s.recovery_hold,has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE') FROM security_recovery_state s,pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE s.singleton AND n.nspname='public' AND c.relname='schema_fingerprint' FOR UPDATE OF s`).Scan(&held, &owner); err != nil {
		return err
	}
	if !held || !owner {
		return errors.New("owned_held_primary_required")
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
	if source != preSubscriptionFingerprint() {
		return errors.New("exact_previous_subscription_schema_required")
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
