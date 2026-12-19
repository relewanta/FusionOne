package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
)

// The checkout ScopeRevision contract stays unchanged. Owner edits use a
// separate content-bound database stamp over the actual campaign snapshot.
func (r *Repository) OwnerPromoRevision(ctx context.Context, p *Promocode) (string, error) {
	copy := *p
	copy.TariffIDs = append([]string{}, p.TariffIDs...)
	sort.Strings(copy.TariffIDs)
	if copy.ExpiresAt.Valid {
		copy.ExpiresAt.Time = copy.ExpiresAt.Time.UTC()
	}
	raw, err := json.Marshal(copy)
	if err != nil {
		return "", err
	}
	return r.OwnerRecordRevision(ctx, "promo", p.Code, fmt.Sprintf("%x", sha256.Sum256(raw)))
}
func (r *Repository) writePromoOwnerAudit(ctx context.Context, p *Promocode, action, before string, fields []string) error {
	var subject string
	if err := r.db.QueryRowContext(ctx, `SELECT owner_audit_id FROM promocodes WHERE code=$1`, p.Code).Scan(&subject); err != nil {
		return err
	}
	after, err := r.OwnerPromoRevision(ctx, p)
	if err != nil {
		return err
	}
	return r.WriteOwnerAudit(ctx, OwnerAudit{Resource: "promo", SubjectID: subject, Action: action, BeforeRevision: before, AfterRevision: after, ChangedFields: fields})
}
func (r *Repository) CreateOwnerPromo(ctx context.Context, p *Promocode) error {
	return r.WithTx(ctx, func(tx *Repository) error {
		if err := tx.validatePromoTariffs(ctx, p.TariffIDs); err != nil {
			return err
		}
		if err := tx.Promocode.Create(ctx, p); err != nil {
			return err
		}
		saved, err := tx.Promocode.GetForUpdate(ctx, p.Code)
		if err != nil {
			return err
		}
		return tx.writePromoOwnerAudit(ctx, saved, "create", "", []string{"promo_type", "reward_value", "max_uses", "expires_at", "only_new", "tariff_ids"})
	})
}
func (r *Repository) UpdateOwnerPromoScope(ctx context.Context, code, revision string, ids []string) error {
	return r.WithTx(ctx, func(tx *Repository) error {
		current, err := tx.Promocode.GetForUpdate(ctx, code)
		if err != nil {
			return err
		}
		if current.PromoType != "discount" {
			return ErrPromoScopeInvalid
		}
		before, err := tx.OwnerPromoRevision(ctx, current)
		if err != nil {
			return err
		}
		if before != revision {
			return ErrPromoScopeConflict
		}
		// Keep the existing campaign/user-grant/checkout semantics under the same lock.
		if err = tx.updateLockedPromoScope(ctx, current, ids); err != nil {
			return err
		}
		saved, err := tx.Promocode.GetForUpdate(ctx, code)
		if err != nil {
			return err
		}
		fields := []string{}
		if current.ScopeRevision() != saved.ScopeRevision() {
			fields = append(fields, "tariff_ids")
		}
		return tx.writePromoOwnerAudit(ctx, saved, "update", before, fields)
	})
}
func (r *Repository) DisableOwnerPromo(ctx context.Context, code, revision string) error {
	return r.WithTx(ctx, func(tx *Repository) error {
		current, err := tx.Promocode.GetForUpdate(ctx, code)
		if err != nil {
			return err
		}
		before, err := tx.OwnerPromoRevision(ctx, current)
		if err != nil {
			return err
		}
		if before != revision {
			return ErrPromoScopeConflict
		}
		if err = tx.DisableAdminPromo(ctx, code); err != nil {
			return err
		}
		saved, err := tx.Promocode.GetForUpdate(ctx, code)
		if err != nil {
			return err
		}
		return tx.writePromoOwnerAudit(ctx, saved, "update", before, []string{"expires_at"})
	})
}
func (r *Repository) OwnerTemplateForUpdate(ctx context.Context, id int) (*SupportTemplate, error) {
	if _, ok := r.db.(*sql.Tx); !ok {
		return nil, fmt.Errorf("template lock requires transaction")
	}
	var p SupportTemplate
	err := r.db.QueryRowContext(ctx, `SELECT id,title,text,created_at FROM support_templates WHERE id=$1 FOR UPDATE`, id).Scan(&p.ID, &p.Title, &p.Text, &p.CreatedAt)
	return &p, err
}
func (r *Repository) CreateOwnerTemplate(ctx context.Context, title, text string) (int, error) {
	var id int
	err := r.WithTx(ctx, func(tx *Repository) error {
		if err := tx.db.QueryRowContext(ctx, `INSERT INTO support_templates(title,text,created_at) VALUES($1,$2,NOW()) RETURNING id`, title, text).Scan(&id); err != nil {
			return err
		}
		saved, err := tx.OwnerTemplateForUpdate(ctx, id)
		if err != nil {
			return err
		}
		after, err := tx.OwnerTemplateRevision(ctx, *saved)
		if err != nil {
			return err
		}
		return tx.WriteOwnerAudit(ctx, OwnerAudit{Resource: "support_template", SubjectID: strconv.Itoa(id), Action: "create", AfterRevision: after, ChangedFields: []string{"title", "text"}})
	})
	return id, err
}
func (r *Repository) LockOwnerNotifications(ctx context.Context) error {
	if _, ok := r.db.(*sql.Tx); !ok {
		return fmt.Errorf("notification lock requires transaction")
	}
	var revision int64
	return r.db.QueryRowContext(ctx, `SELECT revision FROM owner_config_revisions WHERE kind='notifications' FOR UPDATE`).Scan(&revision)
}

func (r *Repository) OwnerTemplateRevision(ctx context.Context, p SupportTemplate) (string, error) {
	p.CreatedAt = p.CreatedAt.UTC()
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return r.OwnerRecordRevision(ctx, "support_template", strconv.Itoa(p.ID), fmt.Sprintf("%x", sha256.Sum256(raw)))
}
func (r *Repository) OwnerNotificationsRevision(ctx context.Context, scenarios []NotificationScenario) (string, error) {
	copy := append([]NotificationScenario{}, scenarios...)
	sort.Slice(copy, func(i, j int) bool { return copy[i].ID < copy[j].ID })
	raw, err := json.Marshal(copy)
	if err != nil {
		return "", err
	}
	return r.OwnerRecordRevision(ctx, "notification_settings", "singleton", fmt.Sprintf("%x", sha256.Sum256(raw)))
}
