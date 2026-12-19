package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// UpgradeFrontendAdmin is an additive, sales-paused R1 extension. It accepts
// only the exact previous canonical schema and leaves security and sales state
// unchanged.
func UpgradeFrontendAdmin(ctx context.Context, db *sql.DB, runtimeRole string) error {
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
	// T-080 production may still have the exact schema before benefit limits.
	// Apply that additive policy migration first, then the admin migration in
	// this same transaction so the deployed upgrade is atomic and retryable.
	if source == preBenefitLimitsFingerprint() {
		if _, err = tx.ExecContext(ctx, benefitLimitsSQL); err != nil {
			return err
		}
		actual, err = catalogHash(ctx, tx)
		if err != nil {
			return err
		}
		source = preFrontendAdminFingerprint()
		if _, err = tx.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton AND schema_version=1`, source, actual); err != nil {
			return err
		}
	}
	if source != Fingerprint() {
		if source != preFrontendAdminFingerprint() {
			return errors.New("exact_previous_frontend_admin_r1_schema_required")
		}
		if _, err = tx.ExecContext(ctx, frontendAdminSQL); err != nil {
			return err
		}
		actual, err = catalogHash(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton AND schema_version=1`, Fingerprint(), actual); err != nil {
			return err
		}
	}
	role := `"` + strings.ReplaceAll(runtimeRole, `"`, `""`) + `"`
	for _, statement := range []string{
		`GRANT SELECT,INSERT,UPDATE ON benefit_rule_daily_budget,benefit_rule_account_budget TO ` + role,
		`GRANT USAGE,SELECT ON SEQUENCE benefit_rule_id_seq TO ` + role,
		`GRANT SELECT,INSERT ON support_internal_notes TO ` + role,
		`GRANT USAGE,SELECT ON SEQUENCE support_internal_notes_id_seq TO ` + role,
		`GRANT SELECT,INSERT,UPDATE,DELETE ON tariffs,tariff_editor_fields TO ` + role,
		`GRANT SELECT,INSERT,UPDATE,DELETE ON bypass_packages,bypass_package_editor_fields TO ` + role,
		`GRANT SELECT,INSERT,UPDATE ON bypass_admin_config TO ` + role,
		`GRANT SELECT,UPDATE ON owner_config_revisions TO ` + role,
		`GRANT SELECT,INSERT,UPDATE ON notification_outbox TO ` + role,
		`GRANT SELECT ON notification_preferences TO ` + role,
		`GRANT SELECT,INSERT,UPDATE,DELETE ON notification_scenarios TO ` + role,
		`GRANT SELECT,INSERT,UPDATE ON mailings TO ` + role,
		`GRANT USAGE,SELECT ON SEQUENCE mailing_id_seq TO ` + role,
		`GRANT SELECT,INSERT,UPDATE,DELETE ON mailing_deliveries TO ` + role,
		`GRANT USAGE,SELECT ON SEQUENCE users_serial_id_seq TO ` + role,
	} {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return tx.Commit()
}
