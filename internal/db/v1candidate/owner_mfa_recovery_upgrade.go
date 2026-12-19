package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// UpgradeOwnerMFARecovery adds the narrowly-scoped recovery capability table
// to the exact released canonical predecessor. Sales must remain paused and the
// recovery fence must be released; startup never performs this DDL.
func UpgradeOwnerMFARecovery(ctx context.Context, db *sql.DB, runtimeRole string) error {
	if !postgresRoleName.MatchString(runtimeRole) {
		return errors.New("invalid_runtime_role")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7008004)`); err != nil {
		return err
	}
	var held, owner, paused bool
	err = tx.QueryRowContext(ctx, `SELECT s.recovery_hold,
 has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE'),
 (SELECT count(*)=4 AND bool_and(mode='paused') FROM sales_policy)
 FROM security_recovery_state s CROSS JOIN pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE s.singleton AND n.nspname='public' AND c.relname='schema_fingerprint' FOR UPDATE OF s`).Scan(&held, &owner, &paused)
	if err != nil || held || !owner || !paused {
		return errors.New("released_paused_owned_primary_required")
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
	if source != preOwnerMFARecoveryFingerprint() {
		return errors.New("exact_previous_owner_mfa_recovery_schema_required")
	}
	if _, err = tx.ExecContext(ctx, ownerMFARecoverySQL); err != nil {
		return err
	}
	role := `"` + strings.ReplaceAll(runtimeRole, `"`, `""`) + `"`
	if _, err = tx.ExecContext(ctx, `GRANT SELECT,INSERT,UPDATE,DELETE ON owner_mfa_recovery TO `+role); err != nil {
		return err
	}
	if err = restrictOwnerMFARecoveryReadOnlyRoles(ctx, tx); err != nil {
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
