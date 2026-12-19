package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// UpgradeSupportDelivery is an additive migration for an R1 primary whose
// sales scopes are non-open. It never changes recovery or sales policy state.
func UpgradeSupportDelivery(ctx context.Context, db *sql.DB, runtimeRole string) error {
	if !postgresRoleName.MatchString(runtimeRole) {
		return errors.New("invalid_runtime_role")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7008002)`); err != nil {
		return err
	}
	var owner, paused bool
	err = tx.QueryRowContext(ctx, `SELECT
 has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE'),
	 (SELECT count(*)=4 AND bool_and(mode IN ('paused','recovery_hold')) FROM sales_policy)
 FROM security_recovery_state s CROSS JOIN pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE s.singleton AND n.nspname='public' AND c.relname='schema_fingerprint' FOR UPDATE OF s`).Scan(&owner, &paused)
	if err != nil || !owner || !paused {
		return errors.New("non_open_owned_primary_required")
	}
	var source, stored string
	if err = tx.QueryRowContext(ctx, `SELECT source_hash,catalog_hash FROM schema_fingerprint WHERE singleton AND schema_version=1 FOR UPDATE`).Scan(&source, &stored); err != nil {
		return err
	}
	actual, err := catalogHash(ctx, tx)
	if err != nil || stored != actual {
		return errors.New("schema_catalog_drift")
	}
	if source == preSupportDeliveryFingerprint() {
		if _, err = tx.ExecContext(ctx, supportDeliverySQL); err != nil {
			return err
		}
		actual, err = catalogHash(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton AND schema_version=1`, Fingerprint(), actual); err != nil {
			return err
		}
	} else if source != Fingerprint() {
		return errors.New("exact_previous_support_delivery_r1_schema_required")
	}
	role := `"` + strings.ReplaceAll(runtimeRole, `"`, `""`) + `"`
	if _, err = tx.ExecContext(ctx, `GRANT SELECT,INSERT,UPDATE ON support_notification_outbox TO `+role); err != nil {
		return err
	}
	return tx.Commit()
}
