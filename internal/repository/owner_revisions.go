package repository

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var ownerContentDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// OwnerRecordRevision binds a database-maintained stamp to the exact record
// snapshot. A read split between record and stamp cannot authorize lost updates:
// both stamp and digest must match the locked current record when writing.
func (r *Repository) OwnerRecordRevision(ctx context.Context, resource, subject, digest string) (string, error) {
	if !ownerContentDigest.MatchString(digest) {
		return "", fmt.Errorf("invalid owner content digest")
	}
	var query string
	switch resource {
	case "user_access":
		query = "SELECT owner_revision FROM users WHERE id=$1"
	case "mailing":
		query = "SELECT owner_revision FROM mailings WHERE id=$1"
	case "tariff":
		query = "SELECT owner_revision FROM tariffs WHERE id=$1"
	case "gb_package":
		query = "SELECT owner_revision FROM bypass_packages WHERE id=$1"
	case "automation":
		query = "SELECT owner_revision FROM automation_rules WHERE id=$1"
	case "team":
		query = "SELECT owner_revision FROM admin_users WHERE id=$1"
	case "bypass_config":
		if subject != "singleton" {
			return "", fmt.Errorf("invalid bypass subject")
		}
		query = "SELECT owner_revision FROM bypass_config WHERE id=TRUE"
	case "promo":
		query = "SELECT owner_revision FROM promocodes WHERE code=$1"
	case "support_template":
		query = "SELECT owner_revision FROM support_templates WHERE id=$1"
	case "notification_settings":
		if subject != "singleton" {
			return "", fmt.Errorf("invalid notifications subject")
		}
		query = "SELECT revision FROM owner_config_revisions WHERE kind='notifications'"
	case "settings":
		if subject != "singleton" {
			return "", fmt.Errorf("invalid settings subject")
		}
		query = "SELECT revision FROM owner_config_revisions WHERE kind='settings'" // no subject parameter
	default:
		return "", fmt.Errorf("unsupported owner revision resource")
	}
	var revision int64
	var err error
	if resource == "settings" || resource == "notification_settings" || resource == "bypass_config" {
		err = r.db.QueryRowContext(ctx, query).Scan(&revision)
	} else {
		err = r.db.QueryRowContext(ctx, query, subject).Scan(&revision)
	}
	if err != nil {
		return "", err
	}
	if revision <= 0 {
		return "", fmt.Errorf("owner revision unavailable")
	}
	return "v1:" + strconv.FormatInt(revision, 10) + ":" + digest, nil
}
func (r *Repository) LockOwnerSettings(ctx context.Context) error {
	if _, ok := r.db.(*sql.Tx); !ok {
		return fmt.Errorf("settings lock requires transaction")
	}
	var revision int64
	return r.db.QueryRowContext(ctx, "SELECT revision FROM owner_config_revisions WHERE kind='settings' FOR UPDATE").Scan(&revision)
}

// BumpOwnerConfigRevision records a successful settings-domain mutation in the
// same transaction as its values and audit event.
func (r *Repository) BumpOwnerConfigRevision(ctx context.Context, kind string) error {
	if _, ok := r.db.(*sql.Tx); !ok || (kind != "settings" && kind != "notifications") {
		return fmt.Errorf("owner config revision requires transaction")
	}
	result, err := r.db.ExecContext(ctx, `UPDATE owner_config_revisions SET revision=revision+1 WHERE kind=$1`, kind)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fmt.Errorf("owner config revision unavailable")
	}
	return nil
}

// Audit stores the stamp only; no content/template/credential hash is persisted.
func ownerAuditVersion(token string) (string, error) {
	if token == "" {
		return "", nil
	}
	fields := strings.Split(token, ":")
	if len(fields) != 3 || fields[0] != "v1" || !ownerContentDigest.MatchString(fields[2]) {
		return "", fmt.Errorf("invalid owner revision token")
	}
	version, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || version <= 0 || strconv.FormatInt(version, 10) != fields[1] {
		return "", fmt.Errorf("invalid owner revision token")
	}
	return "v1:" + fields[1], nil
}
