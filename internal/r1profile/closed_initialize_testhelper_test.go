package r1profile

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
)

// InitializeClosedTest enables authentication ONLY for a new empty isolated TEST
// installation. It cannot release a restore, open sales, publish legal documents
// or authorize native delivery. Migration ownership + first-owner password and
// an explicit closed participant policy are mandatory; every transition is audited.
func InitializeClosedTest(ctx context.Context, dsn, login, password, policyJSON string) error {
	policy, err := parseClosedTestPolicy(policyJSON)
	if err != nil || policy == nil || config.ValidateBootstrapPassword(password) != nil {
		return ErrStartup
	}
	target, e := url.Parse(dsn)
	if e != nil || (target.Scheme != "postgres" && target.Scheme != "postgresql") || !strings.HasPrefix(target.Path, "/fusion_r1_test_") || !regexp.MustCompile(`^/[a-z0-9_]{1,63}$`).MatchString(target.Path) {
		return ErrStartup
	}
	for k := range target.Query() {
		if k != "sslmode" && k != "connect_timeout" {
			return ErrStartup
		}
	}
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if v1candidate.Verify(ctx, db, v1candidate.Fingerprint()) != nil {
		return ErrStartup
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return ErrStartup
	}
	defer tx.Rollback()
	var name string
	var privileged bool
	err = tx.QueryRowContext(ctx, `SELECT current_database(),has_schema_privilege(current_user,'public','CREATE') AND pg_has_role(current_user,c.relowner,'USAGE') FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relname='admin_users'`).Scan(&name, &privileged)
	if err != nil || !privileged || !strings.HasPrefix(name, "fusion_r1_test_") {
		return ErrStartup
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:owner-bootstrap',0))`); err != nil {
		return ErrStartup
	}
	var epoch string
	var held bool
	if tx.QueryRowContext(ctx, `SELECT restore_epoch::text,recovery_hold FROM security_recovery_state WHERE singleton FOR UPDATE`).Scan(&epoch, &held) != nil {
		return ErrStartup
	}
	var ownerCount, ownerID int
	var hash, role string
	if tx.QueryRowContext(ctx, `SELECT count(*) FROM admin_users`).Scan(&ownerCount) != nil || ownerCount != 1 {
		return ErrStartup
	}
	if tx.QueryRowContext(ctx, `SELECT id,password_hash,role FROM admin_users WHERE login=$1 FOR UPDATE`, login).Scan(&ownerID, &hash, &role) != nil || role != "admin" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return ErrStartup
	}
	var replay bool
	if tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE action='closed_test_fresh_initialized' AND safe_diff->>'restore_epoch'=$1 AND safe_diff->>'approval_ref'=$2)`, epoch, policy.approval).Scan(&replay) != nil {
		return ErrStartup
	}
	if replay {
		if held {
			return ErrStartup
		}
		return tx.Commit()
	}
	if !held {
		return ErrStartup
	}
	if _, err = tx.ExecContext(ctx, `LOCK TABLE users,orders,payment_attempts,financial_events,access_periods,remote_identities,vpn_projection IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return ErrStartup
	}
	var empty, onlyBootstrap bool
	if tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM users) AND NOT EXISTS(SELECT 1 FROM orders) AND NOT EXISTS(SELECT 1 FROM payment_attempts) AND NOT EXISTS(SELECT 1 FROM financial_events) AND NOT EXISTS(SELECT 1 FROM access_periods) AND NOT EXISTS(SELECT 1 FROM remote_identities) AND NOT EXISTS(SELECT 1 FROM vpn_projection) AND NOT EXISTS(SELECT 1 FROM revoked_sessions) AND NOT EXISTS(SELECT 1 FROM legal_current), (SELECT count(*) FROM admin_audit WHERE action='sales_recovery_hold')=1 AND (SELECT count(*) FROM admin_audit WHERE action='owner_bootstrap')=1 AND NOT EXISTS(SELECT 1 FROM admin_audit WHERE action NOT IN ('sales_recovery_hold','owner_bootstrap'))`).Scan(&empty, &onlyBootstrap) != nil || !empty || !onlyBootstrap {
		return ErrStartup
	}
	raw, _ := json.Marshal(map[string]any{"restore_epoch": epoch, "approval_ref": policy.approval, "closed_participant_count": len(policy.allowed), "owner_id": ownerID, "sales_opened": false, "legal_published": false, "native_authorized": false})
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'offline-test-owner','fresh_empty_test_only','closed_test_fresh_initialized',$2)`, uuid.NewString(), string(raw)); err != nil {
		return ErrStartup
	}
	if _, err = tx.ExecContext(ctx, `UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp(),revision=revision+1 WHERE singleton AND restore_epoch=$1 AND recovery_hold`, epoch); err != nil {
		return ErrStartup
	}
	return tx.Commit()
}
