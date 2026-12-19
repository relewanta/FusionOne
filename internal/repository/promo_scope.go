package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

var ErrPromoScopeConflict = fmt.Errorf("условия промокода уже изменены; обновите список")
var ErrPromoScopeInvalid = errors.New("некорректные тарифы промокода")

// Share the transaction/lock order with activation: campaign, then user grants.
func (r *Repository) UpdatePromoScope(ctx context.Context, code, revision string, ids []string) error {
	if ids == nil {
		ids = []string{}
	}
	return r.WithTx(ctx, func(tx *Repository) error {
		p, err := tx.Promocode.GetForUpdate(ctx, code)
		if err != nil {
			return err
		}
		if p.PromoType != "discount" {
			return fmt.Errorf("ограничение тарифов доступно для скидок: %w", ErrPromoScopeInvalid)
		}
		if p.ScopeRevision() != revision {
			return ErrPromoScopeConflict
		}
		return tx.updateLockedPromoScope(ctx, p, ids)
	})
}

func (r *Repository) validatePromoTariffs(ctx context.Context, ids []string) error {
	for _, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed == uuid.Nil {
			return ErrPromoScopeInvalid
		}
		var found uuid.UUID
		if err = r.db.QueryRowContext(ctx, `SELECT id FROM tariffs WHERE id=$1 FOR KEY SHARE`, parsed).Scan(&found); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrPromoScopeInvalid
			}
			return err
		}
	}
	return nil
}

func (r *Repository) CreateScopedPromo(ctx context.Context, p *Promocode) error {
	return r.WithTx(ctx, func(tx *Repository) error {
		if err := tx.validatePromoTariffs(ctx, p.TariffIDs); err != nil {
			return err
		}
		return tx.Promocode.Create(ctx, p)
	})
}

// Reuse the exact scope propagation inside an existing owner transaction; WithTx
// starts a NEW SQL transaction and must never be nested under a resource lock.
func (r *Repository) updateLockedPromoScope(ctx context.Context, p *Promocode, ids []string) error {
	if _, ok := r.db.(*sql.Tx); !ok {
		return fmt.Errorf("promo scope requires transaction")
	}
	if p.PromoType != "discount" {
		return fmt.Errorf("ограничение тарифов доступно для скидок: %w", ErrPromoScopeInvalid)
	}
	if ids == nil {
		ids = []string{}
	}
	if err := r.validatePromoTariffs(ctx, ids); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE promocodes SET tariff_ids=$2 WHERE code=$1`, p.Code, pq.Array(ids)); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `UPDATE users u SET discount_tariff_ids=$2 WHERE active_promo_code=$1
 AND active_discount>0 AND NOT EXISTS(SELECT 1 FROM checkout_attempts c WHERE c.discount_id=u.active_discount_id)`, p.Code, pq.Array(ids))
	return err
}
