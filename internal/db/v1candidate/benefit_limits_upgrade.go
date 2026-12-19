package v1candidate

import (
	"context"
	"database/sql"
	"errors"
)

// UpgradeBenefitLimits is additive. It fences canonical writers and requires
// every sales scope paused; it preserves recovery state and earned benefits.
func UpgradeBenefitLimits(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:inbound-policy',0))`); err != nil {
		return err
	}
	var held, owner, paused bool
	if err = tx.QueryRowContext(ctx, `SELECT s.recovery_hold,
 has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE'),
 (SELECT count(*)=4 AND bool_and(mode='paused') FROM sales_policy)
 FROM security_recovery_state s,pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE s.singleton AND n.nspname='public' AND c.relname='schema_fingerprint' FOR UPDATE OF s`).Scan(&held, &owner, &paused); err != nil {
		return err
	}
	if held || !owner || !paused {
		return errors.New("released_paused_owned_primary_required")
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
	if source != preBenefitLimitsFingerprint() {
		return errors.New("exact_previous_benefit_r1_schema_required")
	}
	if _, err = tx.ExecContext(ctx, benefitLimitsSQL); err != nil {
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
