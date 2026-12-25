package v1candidate

import (
	"context"
	"database/sql"
	"errors"
)

// UpgradeActivePaymentAttemptFence upgrades the exact predecessor checkout
// schemas. The older predecessor still needs the paused-sales duplicate check.
// The immediate predecessor keeps all payment rows and can upgrade with sales open.
func UpgradeActivePaymentAttemptFence(ctx context.Context, db *sql.DB, runtimeRole string) error {
	if !postgresRoleName.MatchString(runtimeRole) {
		return errors.New("invalid_runtime_role")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7008001)`); err != nil {
		return err
	}
	if err = salesWriteLock(ctx, tx); err != nil {
		return err
	}
	var safe, owner bool
	err = tx.QueryRowContext(ctx, `SELECT
	 (SELECT count(*)=4 AND bool_and(mode IN ('paused','recovery_hold')) FROM sales_policy),
	 has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE') AND pg_has_role(current_user,$1,'USAGE')
	 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
	 WHERE n.nspname='public' AND c.relname='schema_fingerprint'`, runtimeRole).Scan(&safe, &owner)
	if err != nil || !owner {
		return errors.New("owned_primary_required")
	}
	var source, stored string
	if err = tx.QueryRowContext(ctx, `SELECT source_hash,catalog_hash FROM schema_fingerprint WHERE singleton AND schema_version=1 FOR UPDATE`).Scan(&source, &stored); err != nil {
		return err
	}
	actual, err := catalogHash(ctx, tx)
	if err != nil || stored != actual {
		return errors.New("schema_catalog_drift")
	}
	if source == Fingerprint() {
		return tx.Commit()
	}
	if source == preSubscriptionCheckoutFingerprint() {
		return finishSubscriptionCheckoutUpgrade(ctx, tx)
	}
	if !safe {
		return errors.New("paused_owned_primary_required")
	}
	if source != preActivePaymentAttemptFenceFingerprint() {
		return errors.New("exact_previous_payment_attempt_schema_required")
	}
	var duplicateOwner bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(
	 SELECT 1 FROM payment_attempts WHERE state IN ('creating','unknown','pending')
	 GROUP BY user_id HAVING count(*)>1)`).Scan(&duplicateOwner); err != nil {
		return err
	}
	if duplicateOwner {
		return errors.New("multiple_active_payment_attempts_require_resolution")
	}
	if _, err = tx.ExecContext(ctx, activePaymentAttemptFenceSQL); err != nil {
		return err
	}
	return finishSubscriptionCheckoutUpgrade(ctx, tx)
}

func finishSubscriptionCheckoutUpgrade(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, subscriptionCheckoutSQL); err != nil {
		return err
	}
	actual, err := catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton AND schema_version=1`, Fingerprint(), actual); err != nil {
		return err
	}
	return tx.Commit()
}
