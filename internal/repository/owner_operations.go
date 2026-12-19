package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	actorDomain "remnawave-fusion/internal/domain/actor"
	"strconv"
	"strings"
)

func (r *Repository) OwnerTeamRevision(ctx context.Context, u AdminUser) (string, error) {
	// PasswordHash is deliberately omitted by the public DTO; a password change
	// still advances the forced SQL stamp. Neither value nor hash enters audit.
	u.CreatedAt = u.CreatedAt.UTC()
	raw, err := json.Marshal(u)
	if err != nil {
		return "", err
	}
	return r.OwnerRecordRevision(ctx, "team", strconv.Itoa(u.ID), fmt.Sprintf("%x", sha256.Sum256(raw)))
}
func (r *Repository) CreateOwnerTeamMember(ctx context.Context, u *AdminUser) error {
	return r.WithTx(ctx, func(tx *Repository) error {
		if err := tx.AdminUser.Create(ctx, u); err != nil {
			return err
		}
		saved, err := tx.AdminUser.GetByID(ctx, u.ID)
		if err != nil {
			return err
		}
		after, err := tx.OwnerTeamRevision(ctx, *saved)
		if err != nil {
			return err
		}
		return tx.WriteOwnerAudit(ctx, OwnerAudit{Resource: "team", SubjectID: strconv.Itoa(u.ID), Action: "create", AfterRevision: after, ChangedFields: []string{"login", "credentials", "role", "name", "telegram_id"}})
	})
}
func (r *Repository) DeleteOwnerTeamMember(ctx context.Context, actor, target int, revision string) error {
	return r.deleteOwnerTeamMember(ctx, actor, target, revision, nil)
}

// The hook runs only after current SQL owner/session/protected-row/CAS checks.
func (r *Repository) DeleteOwnerTeamMemberWithRestriction(ctx context.Context, actor, target int, revision string, beforeDelete func(*Repository, *AdminUser, int64) error) error {
	if beforeDelete == nil {
		return ErrAdminAccessProtected
	}
	return r.deleteOwnerTeamMember(ctx, actor, target, revision, beforeDelete)
}
func (r *Repository) deleteOwnerTeamMember(ctx context.Context, actor, target int, revision string, beforeDelete func(*Repository, *AdminUser, int64) error) error {
	if actor == target {
		return ErrAdminAccessProtected
	}
	return r.WithTx(ctx, func(tx *Repository) error {
		// Reuse the legacy protection while keeping lock/CAS/delete/audit on ONE tx.
		user, err := tx.lockProtectedAdmin(ctx, actor, target)
		if err != nil {
			if errors.Is(err, ErrAdminAccessProtected) {
				current, e := tx.AdminUser.GetByID(ctx, actor)
				if errors.Is(e, sql.ErrNoRows) || (e == nil && current.Role != "admin") {
					return actorDomain.ErrForbidden
				}
				if e != nil {
					return e
				}
			}
			return err
		}
		before, err := tx.OwnerTeamRevision(ctx, *user)
		if err != nil {
			return err
		}
		if before != revision {
			return ErrOwnerOperationConflict
		}
		if beforeDelete != nil {
			if err = tx.authorizeOwnerWrite(ctx); err != nil {
				return err
			}
			stampText, e := ownerAuditVersion(before)
			if e != nil {
				return e
			}
			stamp, e := strconv.ParseInt(strings.TrimPrefix(stampText, "v1:"), 10, 64)
			if e != nil {
				return ErrOwnerOperationConflict
			}
			if e = beforeDelete(tx, user, stamp); e != nil {
				return e
			}
		}
		if err = tx.AdminUser.Delete(ctx, target); err != nil {
			return err
		}
		return tx.WriteOwnerAudit(ctx, OwnerAudit{Resource: "team", SubjectID: strconv.Itoa(target), Action: "delete", BeforeRevision: before})
	})
}

var ErrOwnerOperationConflict = fmt.Errorf("owner record changed; reload before retry")

func (r *Repository) OwnerBypassRevision(ctx context.Context, c BypassConfig) (string, error) {
	c.SquadIDs = append([]uuid.UUID{}, c.SquadIDs...)
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return r.OwnerRecordRevision(ctx, "bypass_config", "singleton", fmt.Sprintf("%x", sha256.Sum256(raw)))
}
func (r *Repository) OwnerBypassForUpdate(ctx context.Context) (BypassConfig, error) {
	if _, ok := r.db.(*sql.Tx); !ok {
		return BypassConfig{}, fmt.Errorf("bypass lock requires transaction")
	}
	var c BypassConfig
	var raw []byte
	err := r.db.QueryRowContext(ctx, `SELECT enabled,squad_ids FROM bypass_config WHERE id=TRUE FOR UPDATE`).Scan(&c.Enabled, &raw)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(raw, &c.SquadIDs)
	return c, err
}

// External topology validation belongs to the service and is not claimed to be
// transactional. This command atomically persists local desired state +dirty
// reconciliation markers +audit after its revision/owner checks.
func (r *Repository) SaveOwnerBypass(ctx context.Context, c BypassConfig, revision string) error {
	return r.WithTx(ctx, func(tx *Repository) error {
		current, err := tx.OwnerBypassForUpdate(ctx)
		if err != nil {
			return err
		}
		before, err := tx.OwnerBypassRevision(ctx, current)
		if err != nil {
			return err
		}
		if before != revision {
			return ErrOwnerOperationConflict
		}
		if err = tx.Bypass.SaveConfig(ctx, c); err != nil {
			return err
		}
		if err = tx.Bypass.MarkAllDirty(ctx); err != nil {
			return err
		}
		saved, err := tx.Bypass.Config(ctx)
		if err != nil {
			return err
		}
		after, err := tx.OwnerBypassRevision(ctx, saved)
		if err != nil {
			return err
		}
		fields := []string{}
		if current.Enabled != saved.Enabled {
			fields = append(fields, "enabled")
		}
		old, _ := json.Marshal(current.SquadIDs)
		next, _ := json.Marshal(saved.SquadIDs)
		if string(old) != string(next) {
			fields = append(fields, "squad_ids")
		}
		return tx.WriteOwnerAudit(ctx, OwnerAudit{Resource: "bypass_config", SubjectID: "singleton", Action: "update", BeforeRevision: before, AfterRevision: after, ChangedFields: fields})
	})
}
