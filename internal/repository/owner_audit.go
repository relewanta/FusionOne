package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"regexp"
	"remnawave-fusion/internal/domain/actor"
	"strconv"
)

// OwnerAudit is deliberately a field-name diff, never a raw request/value map.
// Each domain owns its allowed vocabulary; no credentials or support bodies fit.
type OwnerAudit struct {
	Resource, SubjectID, Action, BeforeRevision, AfterRevision string
	ChangedFields                                              []string
	ReasonCode                                                 string
	OperationID                                                uuid.UUID
}

var auditSubjectPattern = regexp.MustCompile(`^([0-9a-f-]{36}|[1-9][0-9]{0,18})$`)
var auditFields = map[string]map[string]bool{
	"guide_image":           {"metadata": true, "delete_requested": true, "purged": true},
	"user_access":           {"expire_at": true, "devices_count": true},
	"mailing":               {"text": true, "buttons": true},
	"tariff":                {"name": true, "description": true, "price": true, "duration_days": true, "included_devices": true, "extra_device_price": true, "is_active": true, "sort_order": true, "squad_uuids": true},
	"gb_package":            {"name": true, "traffic_bytes": true, "price": true, "is_active": true},
	"team":                  {"login": true, "credentials": true, "role": true, "name": true, "telegram_id": true},
	"bypass_config":         {"enabled": true, "squad_ids": true},
	"promo":                 {"promo_type": true, "reward_value": true, "max_uses": true, "expires_at": true, "only_new": true, "tariff_ids": true},
	"support_template":      {"title": true, "text": true},
	"notification_settings": {"enabled": true, "hours": true, "body": true, "button": true, "action": true},
	"settings":              {"r1_quote_settings": true, "app_logo": true, "trial_tariff_id": true, "trial_enabled": true, "trial_days": true, "trial_devices": true, "trial_bypass_gb": true, "legal_revision": true, "legal_draft": true, "landing_faq_text": true, "account_faq_text": true, "account_faq_enabled": true, "terms_url": true, "rules_url": true, "privacy_url": true, "app_name": true, "vpn_apps": true, "support_channel": true, "storage_backend": true, "support_media_max_days": true, "support_media_max_size_mb": true, "guide_articles": true},
	"automation":            {"name": true, "condition_type": true, "condition_value": true, "action_type": true, "action_value": true, "notification_text": true, "is_active": true},
}

// WriteOwnerAudit must run on the SAME transaction as the domain mutation.
// Membership is checked and share-locked after any resource lock wait; a role
// revoked while waiting cannot commit a mutation using stale HTTP claims.
func (r *Repository) WriteOwnerAudit(ctx context.Context, event OwnerAudit) error {
	if _, ok := r.db.(*sql.Tx); !ok {
		return fmt.Errorf("domain audit requires transaction")
	}
	p := actor.FromContext(ctx)
	if err := p.Authorize(actor.Owner, ""); err != nil {
		return err
	}
	id, err := strconv.Atoi(p.ID)
	if err != nil || id <= 0 {
		return actor.ErrForbidden
	}
	allowed, ok := auditFields[event.Resource]
	if !ok || !(auditSubjectPattern.MatchString(event.SubjectID) || ((event.Resource == "settings" || event.Resource == "notification_settings" || event.Resource == "bypass_config") && event.SubjectID == "singleton")) || len(event.BeforeRevision) > 128 || len(event.AfterRevision) > 128 {
		return fmt.Errorf("invalid domain audit")
	}
	if event.Action != "create" && event.Action != "update" && event.Action != "delete" {
		return fmt.Errorf("invalid domain audit action")
	}
	if (event.Action == "create" && (event.BeforeRevision != "" || event.AfterRevision == "")) || (event.Action == "update" && (event.BeforeRevision == "" || event.AfterRevision == "")) || (event.Action == "delete" && (event.BeforeRevision == "" || event.AfterRevision != "")) {
		return fmt.Errorf("invalid audit revision transition")
	}
	before, err := ownerAuditVersion(event.BeforeRevision)
	if err != nil {
		return err
	}
	after, err := ownerAuditVersion(event.AfterRevision)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, field := range event.ChangedFields {
		if !allowed[field] || seen[field] {
			return fmt.Errorf("invalid audit field")
		}
		seen[field] = true
	}
	fields := event.ChangedFields
	if fields == nil {
		fields = []string{}
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	reason := event.ReasonCode
	if reason == "" {
		reason = "owner_" + event.Action
	}
	if reason != "owner_"+event.Action && !(reason == "owner_compensate" && event.Resource == "user_access" && event.Action == "update") {
		return fmt.Errorf("invalid audit reason")
	}
	operation := event.OperationID
	if operation == uuid.Nil {
		operation = uuid.New()
	}
	result, err := r.db.ExecContext(ctx, `WITH authorized AS (SELECT id FROM admin_users WHERE id=$1 AND role='admin' FOR SHARE)
 INSERT INTO owner_domain_audit(actor_id,resource,subject_id,action,reason_code,before_revision,after_revision,changed_fields,operation_id)
 SELECT id,$2,$3,$4,$5,$6,$7,$8::jsonb,$9 FROM authorized`, id, event.Resource, event.SubjectID, event.Action, reason, before, after, string(raw), operation)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return actor.ErrForbidden
	}
	if err != nil {
		return err
	}
	// The authorized CTE above holds the admin row SHARE lock through commit.
	// All-admin revocation takes its UPDATE lock; per-token revocation shares
	// the fingerprint advisory lock. Neither can slip between check and commit.
	return r.checkOwnerSession(ctx, p)
}

// Replayed create commands still require fresh authorization, without adding a
// duplicate audit event or skipping the commit fence.
func (r *Repository) authorizeOwnerWrite(ctx context.Context) error {
	if _, ok := r.db.(*sql.Tx); !ok {
		return fmt.Errorf("owner authorization requires transaction")
	}
	p := actor.FromContext(ctx)
	if err := p.Authorize(actor.Owner, ""); err != nil {
		return err
	}
	id, err := strconv.Atoi(p.ID)
	if err != nil || id <= 0 {
		return actor.ErrForbidden
	}
	var authorized int
	err = r.db.QueryRowContext(ctx, "SELECT id FROM admin_users WHERE id=$1 AND role='admin' FOR SHARE", id).Scan(&authorized)
	if err == sql.ErrNoRows {
		return actor.ErrForbidden
	}
	if err != nil {
		return err
	}
	return r.checkOwnerSession(ctx, p)
}

func (r *Repository) checkOwnerSession(ctx context.Context, p actor.Principal) error {
	if hash, issued, expires, present := p.StaffSessionProof(); present {
		if !ownerContentDigest.MatchString(hash) || issued.IsZero() || !expires.After(issued) {
			return actor.ErrForbidden
		}
		if _, err := r.db.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('fusion:session:'||$1,0))`, hash); err != nil {
			return err
		}
		var revoked bool
		err := r.db.QueryRowContext(ctx, `SELECT clock_timestamp()>=$4 OR EXISTS(SELECT 1 FROM revoked_sessions WHERE token_hash=$1 AND expires_at>clock_timestamp()) OR EXISTS(SELECT 1 FROM session_barriers WHERE kind='admin' AND subject=$2 AND not_before>=$3)`, hash, p.ID, issued, expires).Scan(&revoked)
		if err != nil {
			return err
		}
		if revoked {
			return actor.ErrForbidden
		}
	}
	return nil
}

// AuthorizeOwnerTransaction reuses the current membership/session commit fence
// for canonical stores sharing this primary. Only an authenticated HTTP adapter
// may supply the session proof; no domain write or audit event is performed.
func AuthorizeOwnerTransaction(ctx context.Context, tx *sql.Tx) error {
	if tx == nil {
		return actor.ErrForbidden
	}
	p := actor.FromContext(ctx)
	if _, _, _, present := p.StaffSessionProof(); !present {
		return actor.ErrForbidden
	}
	r := newRepository(nil, tx)
	if err := r.authorizeOwnerWrite(ctx); err != nil {
		return err
	}
	id, err := strconv.Atoi(p.ID)
	if err != nil {
		return actor.ErrForbidden
	}
	denied, err := r.AdminSecurityDenied(ctx, id)
	if err != nil {
		return err
	}
	if denied {
		return actor.ErrForbidden
	}
	return nil
}

// AuthorizeSupportTransaction applies the same session commit fence to both
// support roles. Role/session inputs come only from authenticated adapters.
func AuthorizeSupportTransaction(ctx context.Context, tx *sql.Tx) error {
	if tx == nil {
		return actor.ErrForbidden
	}
	p := actor.FromContext(ctx)
	if p.Authorize(actor.Support, "") != nil {
		return actor.ErrForbidden
	}
	if _, _, _, ok := p.StaffSessionProof(); !ok {
		return actor.ErrForbidden
	}
	id, err := strconv.Atoi(p.ID)
	if err != nil || id < 1 {
		return actor.ErrForbidden
	}
	var role string
	if err = tx.QueryRowContext(ctx, `SELECT role FROM admin_users WHERE id=$1 FOR SHARE`, id).Scan(&role); err != nil || role != p.Role {
		return actor.ErrForbidden
	}
	r := newRepository(nil, tx)
	if err = r.checkOwnerSession(ctx, p); err != nil {
		return err
	}
	denied, err := r.AdminSecurityDenied(ctx, id)
	if err != nil {
		return err
	}
	if denied {
		return actor.ErrForbidden
	}
	return nil
}
