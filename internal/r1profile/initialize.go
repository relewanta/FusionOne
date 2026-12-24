package r1profile

import (
	"context"
	"errors"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/lib/pq"
	"remnawave-fusion/internal/db/v1candidate"
)

// InitializeCanonical runs only in the one-shot init container. The admin
// connection provisions roles on an empty database. DDL runs as fusion_migration.
func InitializeCanonical(ctx context.Context, adminDSN, migrationDSN, runtimeDSN, login, password string) error {
	return initializeCanonical(ctx, adminDSN, migrationDSN, runtimeDSN, login, password, false)
}

// PrepareCanonicalRestoreRoles provisions only the canonical group roles and
// logins on the empty staging database. The archive supplies object ACLs.
func PrepareCanonicalRestoreRoles(ctx context.Context, adminDSN, migrationDSN, runtimeDSN string) error {
	return initializeCanonical(ctx, adminDSN, migrationDSN, runtimeDSN, "", "", true)
}

func initializeCanonical(ctx context.Context, adminDSN, migrationDSN, runtimeDSN, login, password string, rolesOnly bool) error {
	adminURL, err := url.Parse(adminDSN)
	if err != nil || adminURL.Host == "" || adminURL.Path == "" || (adminURL.Scheme != "postgres" && adminURL.Scheme != "postgresql") {
		return errors.New("init_admin_url")
	}
	validRole := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	validQuery := func(u *url.URL, migration bool) bool {
		for key, values := range u.Query() {
			if len(values) != 1 {
				return false
			}
			switch key {
			case "sslmode", "connect_timeout", "application_name":
			case "options":
				if !migration || (values[0] != "-c role=fusion_migration" && values[0] != "-crole=fusion_migration") {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	if !validQuery(adminURL, false) {
		return errors.New("init_admin_url")
	}
	parseLogin := func(dsn string, migration bool) (*url.URL, string, error) {
		u, e := url.Parse(dsn)
		if e != nil || u.Scheme != adminURL.Scheme || u.Host != adminURL.Host || u.Path != adminURL.Path || u.User == nil || !validRole.MatchString(u.User.Username()) || !validQuery(u, migration) {
			return nil, "", errors.New("init_role_url")
		}
		p, ok := u.User.Password()
		if !ok || p == "" {
			return nil, "", errors.New("init_role_password")
		}
		return u, p, nil
	}
	migrationURL, mp, err := parseLogin(migrationDSN, true)
	if err != nil {
		return err
	}
	runtimeURL, rp, err := parseLogin(runtimeDSN, false)
	if err != nil {
		return err
	}
	if migrationURL.User.Username() == runtimeURL.User.Username() {
		return errors.New("init_distinct_roles_required")
	}
	// The official Compose restore takes the same lock in the maintenance
	// database so it can swap the validated staging database into place.
	if !rolesOnly && os.Getenv("R1_INIT_LOCK_DATABASE") == "postgres" {
		controlURL := *adminURL
		controlURL.Path = "/postgres"
		control, e := openPrimary(ctx, controlURL.String())
		if e != nil {
			return errors.New("init_control_connection")
		}
		defer control.Close()
		lock, e := control.Conn(ctx)
		if e != nil {
			return errors.New("init_control_connection")
		}
		defer lock.Close()
		if _, e = lock.ExecContext(ctx, `SELECT pg_advisory_lock(7008098)`); e != nil {
			return errors.New("init_control_lock")
		}
		defer lock.ExecContext(context.Background(), `SELECT pg_advisory_unlock(7008098)`)
	}
	admin, err := openPrimary(ctx, adminDSN)
	if err != nil {
		return errors.New("init_admin_connection")
	}
	defer admin.Close()
	conn, err := admin.Conn(ctx)
	if err != nil {
		return errors.New("init_admin_connection")
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, `SELECT pg_advisory_lock(7008099)`); err != nil {
		return errors.New("init_lock")
	}
	defer conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(7008099)`)
	var empty bool
	if err = conn.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN ('r','v','m','S','p','f'))`).Scan(&empty); err != nil {
		return errors.New("init_catalog")
	}
	if rolesOnly && !empty {
		return errors.New("init_restore_requires_empty_database")
	}
	if empty {
		if migrationURL.User.Username() != "fusion_migration_login" || runtimeURL.User.Username() != "fusion_runtime_login" {
			return errors.New("init_fresh_login_names")
		}
		if err = v1candidate.ProvisionFreshRoles(ctx, admin); err != nil {
			return errors.New("init_roles")
		}
		tx, e := conn.BeginTx(ctx, nil)
		if e != nil {
			return errors.New("init_login_transaction")
		}
		defer tx.Rollback()
		for _, r := range []struct{ name, group, pass string }{
			{"fusion_migration_login", "fusion_migration", mp}, {"fusion_runtime_login", "fusion_runtime", rp},
		} {
			var exists, safe bool
			e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname=$1), COALESCE((SELECT rolcanlogin AND NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls) FROM pg_roles WHERE rolname=$1),false)`, r.name).Scan(&exists, &safe)
			if e != nil || (exists && !safe) {
				return errors.New("init_unsafe_login")
			}
			if !exists {
				if _, e = tx.ExecContext(ctx, `CREATE ROLE `+pq.QuoteIdentifier(r.name)+` LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD `+pq.QuoteLiteral(r.pass)); e != nil {
					return errors.New("init_create_login")
				}
			}
			if _, e = tx.ExecContext(ctx, `GRANT `+pq.QuoteIdentifier(r.group)+` TO `+pq.QuoteIdentifier(r.name)); e != nil {
				return errors.New("init_grant_login")
			}
		}
		if tx.Commit() != nil {
			return errors.New("init_login_commit")
		}
	}
	if rolesOnly {
		return nil
	}
	q := migrationURL.Query()
	q.Set("options", "-c role=fusion_migration")
	migrationURL.RawQuery = q.Encode()
	// DDL and commits on a fresh PostgreSQL data volume can take longer
	// than a serving query. Keep this budget confined to the init migrator.
	db, err := openPrimaryWithBudget(ctx, migrationURL.String(), 60*time.Second)
	if err != nil {
		return errors.New("init_migration_connection")
	}
	defer db.Close()
	var migrationRole string
	if db.QueryRowContext(ctx, `SELECT current_user`).Scan(&migrationRole) != nil || migrationRole != "fusion_migration" {
		return errors.New("init_migration_role")
	}
	runtime, err := openPrimary(ctx, runtimeDSN)
	if err != nil {
		return errors.New("init_runtime_connection")
	}
	defer runtime.Close()
	var safe bool
	err = runtime.QueryRowContext(ctx, `SELECT NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
 AND NOT pg_has_role(current_user,'fusion_migration','MEMBER') AND NOT pg_has_role(session_user,'fusion_migration','MEMBER')
 AND pg_has_role(current_user,'fusion_runtime','USAGE')
 AND NOT has_schema_privilege(current_user,'public','CREATE')
 AND NOT has_database_privilege(current_user,current_database(),'CREATE')
 FROM pg_roles r WHERE rolname=current_user`).Scan(&safe)
	if err != nil || !safe {
		return errors.New("init_unsafe_runtime")
	}
	if empty {
		if err = v1candidate.InstallInitialized(ctx, db); err != nil {
			return errors.New("init_install")
		}
	} else {
		// Existing migrations enforce their own catalog, ownership and sales fences.
		if err = v1candidate.VerifyCurrent(ctx, db); err != nil {
			if err = v1candidate.UpgradeBusinessSettings(ctx, db); err != nil {
				// The active-attempt fence is a separate predecessor migration for
				// installations that already have business settings.
				if err = v1candidate.UpgradeActivePaymentAttemptFence(ctx, db, "fusion_runtime"); err != nil {
					return errors.New("init_incompatible_schema")
				}
			}
		}
	}
	if v1candidate.VerifyCurrent(ctx, db) != nil || v1candidate.VerifyCurrent(ctx, runtime) != nil {
		return errors.New("init_schema_verification")
	}
	if runtime.QueryRowContext(ctx, `SELECT NOT has_table_privilege(current_user,'public.schema_fingerprint','INSERT,UPDATE,DELETE,TRUNCATE')
 AND NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname='public' AND pg_has_role(current_user,c.relowner,'MEMBER'))`).Scan(&safe) != nil || !safe {
		return errors.New("init_unsafe_runtime_grants")
	}
	var owners int
	if db.QueryRowContext(ctx, `SELECT count(*) FROM admin_users`).Scan(&owners) != nil {
		return errors.New("init_owner_count")
	}
	if owners == 0 {
		// Only resume the initial, untouched recovery fence after an interrupted install.
		var fresh bool
		err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM security_recovery_state s WHERE s.singleton AND s.recovery_hold AND s.revision=1 AND s.restore_completed_at IS NULL
  AND (SELECT count(*) FROM admin_audit WHERE action='sales_recovery_hold' AND reason='restore_closed' AND safe_diff->>'restore_epoch'=s.restore_epoch::text)=1
  AND NOT EXISTS(SELECT 1 FROM users) AND NOT EXISTS(SELECT 1 FROM orders) AND NOT EXISTS(SELECT 1 FROM payment_attempts)
  AND (SELECT count(*)=4 AND bool_and(mode='recovery_hold' AND revision=1) FROM sales_policy))`).Scan(&fresh)
		if err != nil || !fresh {
			return errors.New("init_owner_requires_fresh_install")
		}
		if password == "" && os.Getenv("ADMIN_PASSWORD_FILE") != "" {
			b, e := os.ReadFile(os.Getenv("ADMIN_PASSWORD_FILE"))
			if e != nil {
				return errors.New("init_owner_secret")
			}
			password = strings.TrimRight(string(b), "\r\n")
		}
		if BootstrapCanonicalOwner(ctx, migrationURL.String(), login, password) != nil {
			return errors.New("init_owner_bootstrap")
		}
	}
	return nil
}
