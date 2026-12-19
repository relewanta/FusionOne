package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
)

var postgresRoleName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

type schemaExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func installGuideMedia(ctx context.Context, q schemaExecutor) error {
	_, err := q.ExecContext(ctx, guideMediaSQL)
	return err
}

// UpgradeGuideMedia applies the штатная guide_media extension only to the
// exact canonical schema while recovery_hold is active. DDL and fingerprint
// advancement commit together, so a failure leaves the old schema usable.
func UpgradeGuideMedia(ctx context.Context, db *sql.DB, runtimeRole string) error {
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
	var held, owner bool
	if err = tx.QueryRowContext(ctx, `SELECT s.recovery_hold,has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE') FROM public.security_recovery_state s CROSS JOIN pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE s.singleton AND n.nspname='public' AND c.relname='schema_fingerprint' FOR UPDATE OF s`).Scan(&held, &owner); err != nil {
		return err
	}
	if !held || !owner {
		return errors.New("held_owned_canonical_database_required")
	}
	var source, stored string
	if err = tx.QueryRowContext(ctx, `SELECT source_hash,catalog_hash FROM public.schema_fingerprint WHERE singleton AND schema_version=1 FOR UPDATE`).Scan(&source, &stored); err != nil {
		return err
	}
	actual, err := catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if stored != actual {
		return errors.New("schema_catalog_drift")
	}
	if source == Fingerprint() {
		if err = grantGuideMediaRuntime(ctx, tx, runtimeRole); err != nil {
			return err
		}
		return tx.Commit()
	}
	if source != preGuideMediaFingerprint() {
		return errors.New("exact_pre_guide_media_r1_schema_required")
	}
	if err = installGuideMedia(ctx, tx); err != nil {
		return err
	}
	actual, err = catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE public.schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton AND schema_version=1`, Fingerprint(), actual); err != nil {
		return err
	}
	if err = grantGuideMediaRuntime(ctx, tx, runtimeRole); err != nil {
		return err
	}
	return tx.Commit()
}

func grantGuideMediaRuntime(ctx context.Context, tx *sql.Tx, role string) error {
	var exists, privileged bool
	if err := tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM pg_roles WHERE rolname=$1),
		COALESCE((SELECT rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls FROM pg_roles WHERE rolname=$1),true)
		OR EXISTS(SELECT 1 FROM pg_roles p WHERE (p.rolsuper OR p.rolcreatedb OR p.rolcreaterole OR p.rolreplication OR p.rolbypassrls OR p.rolname IN ('pg_read_all_data','pg_write_all_data')) AND pg_has_role($1,p.oid,'MEMBER'))`, role).Scan(&exists, &privileged); err != nil {
		return err
	}
	if !exists || privileged {
		return errors.New("least_privilege_runtime_role_required")
	}
	quoted := `"` + strings.ReplaceAll(role, `"`, `""`) + `"`
	for _, statement := range []string{
		`GRANT SELECT,INSERT,UPDATE ON public.settings,public.guide_images TO ` + quoted,
		`GRANT SELECT,INSERT ON public.owner_domain_audit TO ` + quoted,
		`GRANT USAGE,SELECT ON SEQUENCE public.guide_image_owner_revision_seq,public.owner_domain_audit_id_seq TO ` + quoted,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}
