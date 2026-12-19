package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// UpgradeTariffDeviceIndependence adds per-tariff included-device terms.
// It takes the ordinary-sale admission fence while changing the schema and
// copies the existing shared value to every tariff before enabling variation.
func UpgradeTariffDeviceIndependence(ctx context.Context, db *sql.DB, runtimeRole string) error {
	if !postgresRoleName.MatchString(runtimeRole) {
		return errors.New("invalid_runtime_role")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7008005)`); err != nil {
		return err
	}
	if err = salesWriteLock(ctx, tx); err != nil {
		return err
	}
	var held, owner bool
	err = tx.QueryRowContext(ctx, `SELECT s.recovery_hold,
 has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE')
 FROM security_recovery_state s CROSS JOIN pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE s.singleton AND n.nspname='public' AND c.relname='schema_fingerprint' FOR UPDATE OF s`).Scan(&held, &owner)
	if err != nil || held || !owner {
		return errors.New("released_owned_primary_required")
	}
	var source, stored string
	if err = tx.QueryRowContext(ctx, `SELECT source_hash,catalog_hash FROM schema_fingerprint WHERE singleton AND schema_version=1 FOR UPDATE`).Scan(&source, &stored); err != nil {
		return err
	}
	actual, err := catalogHash(ctx, tx)
	if err != nil || stored != actual {
		return errors.New("schema_catalog_drift")
	}
	if source == Fingerprint() || source == preBusinessSettingsFingerprint() {
		return tx.Commit()
	}
	if source != preTariffDeviceIndependenceFingerprint() {
		return errors.New("exact_previous_tariff_device_schema_required")
	}
	if _, err = tx.ExecContext(ctx, tariffDeviceIndependenceSQL); err != nil {
		return err
	}
	actual, err = catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton AND schema_version=1`, preBusinessSettingsFingerprint(), actual); err != nil {
		return err
	}
	role := `"` + strings.ReplaceAll(runtimeRole, `"`, `""`) + `"`
	if _, err = tx.ExecContext(ctx, `GRANT SELECT,INSERT,UPDATE,DELETE ON tariffs,access_periods TO `+role); err != nil {
		return err
	}
	return tx.Commit()
}
