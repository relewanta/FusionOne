package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// RestrictOwnerMFARecoveryReadOnlyRoles corrects the grant produced by the
// historical recovery-table SQL without changing schema or data. Roles that
// can only SELECT admin_users may read encrypted snapshots, but cannot mutate
// Owner recovery tokens. It is safe to run repeatedly.
func RestrictOwnerMFARecoveryReadOnlyRoles(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7008004)`); err != nil {
		return err
	}
	var source, stored string
	if err = tx.QueryRowContext(ctx, `SELECT source_hash,catalog_hash FROM public.schema_fingerprint WHERE singleton AND schema_version=1 FOR UPDATE`).Scan(&source, &stored); err != nil {
		return err
	}
	actual, err := catalogHash(ctx, tx)
	if err != nil || source != Fingerprint() || stored != actual {
		return errors.New("exact_verified_canonical_schema_required")
	}
	var owner bool
	if err = tx.QueryRowContext(ctx, `SELECT has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE') FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relname='owner_mfa_recovery'`).Scan(&owner); err != nil || !owner {
		return errors.New("owned_owner_recovery_table_required")
	}
	if err = restrictOwnerMFARecoveryReadOnlyRoles(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

type aclExecutor interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func restrictOwnerMFARecoveryReadOnlyRoles(ctx context.Context, q aclExecutor) error {
	rows, err := q.QueryContext(ctx, `SELECT p.rolname,bool_or(a.privilege_type IN ('INSERT','UPDATE','DELETE'))
	FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
	CROSS JOIN LATERAL aclexplode(COALESCE(c.relacl,acldefault('r',c.relowner))) a
	JOIN pg_roles p ON p.oid=a.grantee
	WHERE n.nspname='public' AND c.relname='admin_users' AND a.grantee<>c.relowner
	GROUP BY p.rolname ORDER BY p.rolname`)
	if err != nil {
		return err
	}
	readOnlyRoles := make([]string, 0)
	for rows.Next() {
		var role string
		var canWrite bool
		if err = rows.Scan(&role, &canWrite); err != nil {
			return err
		}
		if canWrite || !postgresRoleName.MatchString(role) {
			continue
		}
		readOnlyRoles = append(readOnlyRoles, role)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, role := range readOnlyRoles {
		quoted := `"` + strings.ReplaceAll(role, `"`, `""`) + `"`
		if _, err = q.ExecContext(ctx, `REVOKE INSERT,UPDATE,DELETE ON TABLE public.owner_mfa_recovery FROM `+quoted); err != nil {
			return err
		}
	}
	return nil
}
