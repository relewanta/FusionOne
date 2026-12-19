package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"remnawave-fusion/internal/recovery"
	"strconv"
)

// SecurityDenied is used for NEW authentication and all current-cookie paths.
// Neither restored roles nor a fresh epoch can bypass a pending credential reset.
func (r *Repository) SecurityDenied(ctx context.Context, kind, subject string) (bool, error) {
	var denied bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind=$1 AND subject_id=$2 AND kind IN ('role_remove','ban','auth_revision','password_change'))`, kind, subject).Scan(&denied)
	return denied, err
}
func (r *Repository) AdminSecurityDenied(ctx context.Context, id int) (bool, error) {
	a, err := r.AdminUser.GetByID(ctx, id)
	if err != nil {
		return true, err
	}
	subject := AdminSecuritySubject(a)
	if subject == "" {
		return true, recovery.ErrInvalid
	}
	return r.SecurityDenied(ctx, "admin", subject)
}
func SecurityIntentHash(s recovery.SecurityIntent) string {
	raw, _ := json.Marshal(s)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ReplaySecurityRestriction is an offline, restrictive-only transaction. Its
// caller must hold candidate ingress/reconcile closed across both databases.
// Operation ID hash conflicts never overwrite an earlier restriction.
func (r *Repository) ReplaySecurityRestriction(ctx context.Context, epoch string, s recovery.SecurityIntent) error {
	return r.projectSecurityRestriction(ctx, epoch, s, "confirmed")
}
func (r *Repository) PendingSecurityRestriction(ctx context.Context, epoch string, s recovery.SecurityIntent) error {
	return r.projectSecurityRestriction(ctx, epoch, s, "pending")
}
func (r *Repository) projectSecurityRestriction(ctx context.Context, epoch string, s recovery.SecurityIntent, protection string) error {
	if s.Validate() != nil {
		return recovery.ErrInvalid
	}
	id, err := uuid.Parse(epoch)
	if err != nil || id == uuid.Nil || id.String() != epoch {
		return recovery.ErrInvalid
	}
	return r.WithTx(ctx, func(tx *Repository) error {
		if _, err := tx.db.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:security-replay',0))`); err != nil {
			return err
		}
		var existing string
		err := tx.db.QueryRowContext(ctx, `SELECT payload_hash FROM security_restrictions WHERE operation_id=$1`, s.OperationID).Scan(&existing)
		if err == nil {
			if existing != SecurityIntentHash(s) {
				return recovery.ErrConflict
			}
			if protection == "confirmed" {
				_, err = tx.db.ExecContext(ctx, `UPDATE security_restrictions SET protection_state='confirmed' WHERE operation_id=$1`, s.OperationID)
				return err
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		subject := s.SubjectID
		if s.SubjectKind == "admin" {
			a, err := tx.ResolveAdminSecuritySubject(ctx, subject)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				subject = strconv.Itoa(a.ID)
				if _, err = tx.db.ExecContext(ctx, `SELECT id FROM admin_users WHERE id=$1 FOR UPDATE`, a.ID); err != nil {
					return err
				}
				// Only cap an existing higher role. Never re-enable a removed/unknown role.
				if s.Kind == "role_downgrade" {
					if _, err = tx.db.ExecContext(ctx, `UPDATE admin_users SET role='moderator' WHERE id=$1 AND role='admin'`, a.ID); err != nil {
						return err
					}
				}
				if err = tx.RevokeAllSessions(ctx, "admin", subject); err != nil {
					return err
				}
			}
		} else if s.SubjectKind == "user" {
			user, err := uuid.Parse(subject)
			if err != nil || user == uuid.Nil || user.String() != subject {
				return recovery.ErrInvalid
			}
			if s.Kind == "ban" {
				if _, err = tx.db.ExecContext(ctx, `UPDATE users SET access_state='banned',disabled_reason='security_replay' WHERE id=$1`, subject); err != nil {
					return err
				}
			}
			if err = tx.RevokeAllSessions(ctx, "user", subject); err != nil {
				return err
			}
		}
		_, err = tx.db.ExecContext(ctx, `INSERT INTO security_restrictions(operation_id,subject_kind,subject_id,revision,kind,payload_hash,restore_epoch,protection_state) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, s.OperationID, s.SubjectKind, s.SubjectID, s.Revision, s.Kind, SecurityIntentHash(s), epoch, protection)
		return err
	})
}
