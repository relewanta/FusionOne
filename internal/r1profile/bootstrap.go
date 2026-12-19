package r1profile

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
)

// BootstrapCanonicalOwner is explicit offline initialization, never a startup
// default. Replays cannot reset a password, restore a removed role or add staff.
func BootstrapCanonicalOwner(ctx context.Context, dsn, login, password string) error {
	if strings.TrimSpace(login) == "" || login != strings.TrimSpace(login) || config.ValidateBootstrapPassword(password) != nil {
		return fmt.Errorf("%w: owner_bootstrap_validation", ErrStartup)
	}
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return fmt.Errorf("%w: owner_bootstrap_connection", ErrStartup)
	}
	defer db.Close()
	if v1candidate.Verify(ctx, db, v1candidate.Fingerprint()) != nil {
		return fmt.Errorf("%w: owner_bootstrap_schema", ErrStartup)
	}
	var privileged bool
	if db.QueryRowContext(ctx, `SELECT has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE') FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relname='admin_users'`).Scan(&privileged) != nil || !privileged {
		return fmt.Errorf("%w: owner_bootstrap_privileges", ErrStartup)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%w: owner_bootstrap_transaction", ErrStartup)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:owner-bootstrap',0))`); err != nil {
		return fmt.Errorf("%w: owner_bootstrap_lock", ErrStartup)
	}
	var count int
	if tx.QueryRowContext(ctx, `SELECT count(*) FROM admin_users`).Scan(&count) != nil {
		return fmt.Errorf("%w: owner_bootstrap_owner_count", ErrStartup)
	}
	if count > 0 {
		var role, hash string
		if tx.QueryRowContext(ctx, `SELECT role,password_hash FROM admin_users WHERE login=$1 FOR UPDATE`, login).Scan(&role, &hash) != nil || role != "admin" {
			return fmt.Errorf("%w: owner_bootstrap_existing_owner", ErrStartup)
		}
		// Replay is read-only. Release row/advisory locks before expensive bcrypt
		// comparison so parallel invocations cannot exhaust the SQL I/O budget.
		if tx.Rollback() != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
			return fmt.Errorf("%w: owner_bootstrap_existing_owner", ErrStartup)
		}
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("%w: owner_bootstrap_password_hash", ErrStartup)
	}
	var id int
	if tx.QueryRowContext(ctx, `INSERT INTO admin_users(login,password_hash,role) VALUES($1,$2,'admin') RETURNING id`, login, string(hash)).Scan(&id) != nil {
		return fmt.Errorf("%w: owner_bootstrap_insert_owner", ErrStartup)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'offline-owner','explicit_first_owner','owner_bootstrap','{"owner_initialized":true}')`, uuid.NewString())
	if err != nil || tx.Commit() != nil {
		return fmt.Errorf("%w: owner_bootstrap_audit_commit", ErrStartup)
	}
	return nil
}
