// Package v1candidate installs the clean R1 baseline in an EMPTY database.
// Default startup verifies this schema; installation is an explicit empty-DB step.
// Legacy migration history is never interpreted as canonical schema.
package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/google/uuid"
)

//go:embed schema.sql
var schemaSQL string

//go:embed staff_security.sql
var staffSecuritySQL string

//go:embed support.sql
var supportSQL string

//go:embed support_team.sql
var supportTeamSQL string

//go:embed support_templates.sql
var supportTemplatesSQL string

//go:embed support_files.sql
var supportFilesSQL string

//go:embed subscription.sql
var subscriptionSQL string

//go:embed payment_timing.sql
var paymentTimingSQL string

//go:embed refund_timing.sql
var refundTimingSQL string

func preSubscriptionFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL))
	return hex.EncodeToString(h[:])
}

func prePaymentTimingFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL))
	return hex.EncodeToString(h[:])
}

func preRefundTimingFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL))
	return hex.EncodeToString(h[:])
}

//go:embed callback_statuses.sql
var callbackStatusesSQL string

func preCallbackStatusesFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL))
	return hex.EncodeToString(h[:])
}

//go:embed finance_settings.sql
var financeSettingsSQL string

func preFinanceSettingsFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL + callbackStatusesSQL))
	return hex.EncodeToString(h[:])
}

//go:embed activation_source.sql
var activationSourceSQL string

//go:embed guide_media.sql
var guideMediaSQL string

//go:embed benefit_limits.sql
var benefitLimitsSQL string

//go:embed frontend_admin.sql
var frontendAdminSQL string

//go:embed support_delivery.sql
var supportDeliverySQL string

//go:embed operation_leases.sql
var operationLeasesSQL string

//go:embed owner_mfa_recovery.sql
var ownerMFARecoverySQL string

//go:embed tariff_device_independence.sql
var tariffDeviceIndependenceSQL string

func preOperationLeasesFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL + callbackStatusesSQL + financeSettingsSQL + activationSourceSQL + guideMediaSQL + benefitLimitsSQL + frontendAdminSQL + supportDeliverySQL))
	return hex.EncodeToString(h[:])
}

func preActivationSourceFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL + callbackStatusesSQL + financeSettingsSQL))
	return hex.EncodeToString(h[:])
}

//go:embed business_settings.sql
var businessSettingsSQL string

//go:embed active_payment_attempt_fence.sql
var activePaymentAttemptFenceSQL string

//go:embed subscription_checkout.sql
var subscriptionCheckoutSQL string

func schemaBeforeBusinessSettings() string {
	return schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL + callbackStatusesSQL + financeSettingsSQL + activationSourceSQL + guideMediaSQL + benefitLimitsSQL + frontendAdminSQL + supportDeliverySQL + operationLeasesSQL + ownerMFARecoverySQL + tariffDeviceIndependenceSQL
}

func preBusinessSettingsFingerprint() string {
	sum := sha256.Sum256([]byte(schemaBeforeBusinessSettings()))
	return hex.EncodeToString(sum[:])
}

func Fingerprint() string {
	sum := sha256.Sum256([]byte(schemaBeforeBusinessSettings() + businessSettingsSQL + activePaymentAttemptFenceSQL + subscriptionCheckoutSQL))
	return hex.EncodeToString(sum[:])
}

func preSubscriptionCheckoutFingerprint() string {
	sum := sha256.Sum256([]byte(schemaBeforeBusinessSettings() + businessSettingsSQL + activePaymentAttemptFenceSQL))
	return hex.EncodeToString(sum[:])
}

func preActivePaymentAttemptFenceFingerprint() string {
	sum := sha256.Sum256([]byte(schemaBeforeBusinessSettings() + businessSettingsSQL))
	return hex.EncodeToString(sum[:])
}

func preTariffDeviceIndependenceFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL + callbackStatusesSQL + financeSettingsSQL + activationSourceSQL + guideMediaSQL + benefitLimitsSQL + frontendAdminSQL + supportDeliverySQL + operationLeasesSQL + ownerMFARecoverySQL))
	return hex.EncodeToString(h[:])
}

func preOwnerMFARecoveryFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL + callbackStatusesSQL + financeSettingsSQL + activationSourceSQL + guideMediaSQL + benefitLimitsSQL + frontendAdminSQL + supportDeliverySQL + operationLeasesSQL))
	return hex.EncodeToString(h[:])
}

func preSupportDeliveryFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL + callbackStatusesSQL + financeSettingsSQL + activationSourceSQL + guideMediaSQL + benefitLimitsSQL + frontendAdminSQL))
	return hex.EncodeToString(h[:])
}

func preFrontendAdminFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL + callbackStatusesSQL + financeSettingsSQL + activationSourceSQL + guideMediaSQL + benefitLimitsSQL))
	return hex.EncodeToString(h[:])
}

func preGuideMediaFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL + callbackStatusesSQL + financeSettingsSQL + activationSourceSQL))
	return hex.EncodeToString(h[:])
}

func preBenefitLimitsFingerprint() string {
	h := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL + supportFilesSQL + subscriptionSQL + paymentTimingSQL + refundTimingSQL + callbackStatusesSQL + financeSettingsSQL + activationSourceSQL + guideMediaSQL))
	return hex.EncodeToString(h[:])
}

// Catalog fingerprint uses logical definitions rather than OIDs, owner names or
// data. Restores must also enforce the independent role/permission policy.
func catalogHash(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) (string, error) {
	// information_schema omits relations invisible to the verifier's role. Never
	// accept a partial catalog as proof of the complete installed schema.
	visibility, err := q.QueryContext(ctx, `SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN ('r','p','v','m','f') AND NOT has_table_privilege(c.oid,'SELECT') LIMIT 1`)
	if err != nil {
		return "", err
	}
	hidden := visibility.Next()
	err = visibility.Err()
	visibility.Close()
	if err != nil {
		return "", err
	}
	if hidden {
		return "", errors.New("schema_catalog_visibility_required")
	}
	rows, err := q.QueryContext(ctx, `SELECT description FROM (
 SELECT 'column:'||table_name||':'||ordinal_position||':'||column_name||':'||data_type||':'||udt_name||':'||is_nullable||':'||COALESCE(column_default,'') description FROM information_schema.columns WHERE table_schema='public'
 UNION ALL SELECT 'constraint:'||c.relname||':'||k.conname||':'||pg_get_constraintdef(k.oid) FROM pg_constraint k JOIN pg_class c ON c.oid=k.conrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public'
 UNION ALL SELECT 'index:'||tablename||':'||indexname||':'||indexdef FROM pg_indexes WHERE schemaname='public'
 UNION ALL SELECT 'trigger:'||c.relname||':'||t.tgname||':'||pg_get_triggerdef(t.oid) FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND NOT t.tgisinternal
 UNION ALL SELECT 'view:'||viewname||':'||definition FROM pg_views WHERE schemaname='public'
 UNION ALL SELECT 'function:'||p.proname||':'||pg_get_functiondef(p.oid) FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname='public' AND p.prokind='f'
 ) s ORDER BY description`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	h := sha256.New()
	for rows.Next() {
		var value string
		if err = rows.Scan(&value); err != nil {
			return "", err
		}
		fmt.Fprintln(h, value)
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

//go:embed roles.sql
var rolesSQL string

// ProvisionFreshRoles is reserved for an empty database and an administrative connection.
func ProvisionFreshRoles(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7008001)`); err != nil {
		return err
	}
	var n int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN ('r','v','m','S','p','f')`).Scan(&n); err != nil || n != 0 {
		return errors.New("empty_database_required")
	}
	if _, err = tx.ExecContext(ctx, rolesSQL); err != nil {
		return err
	}
	return tx.Commit()
}

func InstallFresh(ctx context.Context, db *sql.DB) error { return installFresh(ctx, db, false) }

// InstallInitialized commits the baseline and initial recovery fence together.
func InstallInitialized(ctx context.Context, db *sql.DB) error { return installFresh(ctx, db, true) }

func installFresh(ctx context.Context, db *sql.DB, initialize bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7008001)`); err != nil {
		return err
	}
	var existing int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN ('r','v','m','S','p')`).Scan(&existing); err != nil {
		return err
	}
	if existing != 0 {
		return errors.New("fresh_database_required")
	}
	if _, err = tx.ExecContext(ctx, schemaSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, staffSecuritySQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, supportSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, supportTeamSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, supportTemplatesSQL); err != nil {
		return err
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
	if _, err = tx.ExecContext(ctx, guideMediaSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, benefitLimitsSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, frontendAdminSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, supportDeliverySQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, operationLeasesSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, ownerMFARecoverySQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, tariffDeviceIndependenceSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, businessSettingsSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, activePaymentAttemptFenceSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, subscriptionCheckoutSQL); err != nil {
		return err
	}
	if err = restrictOwnerMFARecoveryReadOnlyRoles(ctx, tx); err != nil {
		return err
	}
	hash, err := catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO schema_fingerprint VALUES(true,1,$1,$2)`, Fingerprint(), hash); err != nil {
		return err
	}
	if initialize {
		epoch := uuid.NewString()
		if _, err = tx.ExecContext(ctx, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,true,1)`, epoch); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO sales_policy(scope,mode,revision,actor,reason) SELECT scope,'recovery_hold',1,'system','restore_closed' FROM unnest(ARRAY['all','ordinary_period','device_extension','bypass_pack']) scope`); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'system','restore_closed','sales_recovery_hold',jsonb_build_object('restore_epoch',$2::text))`, uuid.NewString(), epoch); err != nil {
			return err
		}
	}
	// The runtime must never be able to forge the schema fingerprint.
	var roleExists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname='fusion_runtime')`).Scan(&roleExists); err != nil {
		return err
	}
	if roleExists {
		if _, err = tx.ExecContext(ctx, `REVOKE ALL ON schema_fingerprint FROM fusion_runtime`); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `GRANT SELECT ON schema_fingerprint TO fusion_runtime`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// VerifyCurrent requires the fully upgraded schema for serving traffic.
func VerifyCurrent(ctx context.Context, db *sql.DB) error {
	if err := Verify(ctx, db, Fingerprint()); err != nil {
		return err
	}
	var source string
	if err := db.QueryRowContext(ctx, `SELECT source_hash FROM schema_fingerprint WHERE singleton AND schema_version=1`).Scan(&source); err != nil {
		return err
	}
	if source != Fingerprint() {
		return errors.New("schema_upgrade_required")
	}
	return nil
}

func Verify(ctx context.Context, db *sql.DB, expected string) error {
	if expected != Fingerprint() {
		return errors.New("schema_fingerprint_mismatch")
	}
	var source, stored string
	if err := db.QueryRowContext(ctx, `SELECT source_hash,catalog_hash FROM schema_fingerprint WHERE singleton AND schema_version=1`).Scan(&source, &stored); err != nil {
		return err
	}
	actual, err := catalogHash(ctx, db)
	if err != nil {
		return err
	}
	var fence bool
	if err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_indexes WHERE schemaname='public' AND indexname='one_creating_attempt_per_user')`).Scan(&fence); err != nil {
		return err
	}
	if source != expected || stored != actual || !fence {
		return errors.New("schema_fingerprint_mismatch")
	}
	return nil
}
