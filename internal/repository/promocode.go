package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Promocode struct {
	Code        string
	PromoType   string
	RewardValue float64
	CurrentUses int
	MaxUses     int
	ExpiresAt   sql.NullTime
	OnlyNew     bool
	TariffIDs   []string
}

func (p *Promocode) ScopeRevision() string {
	ids := append([]string(nil), p.TariffIDs...)
	sort.Strings(ids)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(p.Code+":"+strings.Join(ids, ","))))
}

type PromocodeRepository interface {
	GetForUpdate(ctx context.Context, code string) (*Promocode, error)
	IsUsedByUser(ctx context.Context, userID uuid.UUID, code string) (bool, error)
	IncrementAndGetReward(ctx context.Context, code string) (promoType string, rewardValue float64, err error)
	RecordUserUsage(ctx context.Context, userID uuid.UUID, code string) error
	RollbackUsage(ctx context.Context, userID uuid.UUID, code string) error
	Create(ctx context.Context, promo *Promocode) error
	ListAll(ctx context.Context) ([]Promocode, error)
	Delete(ctx context.Context, code string) error
}

type promocodeRepo struct {
	db DBTX
}

func (r *promocodeRepo) GetForUpdate(ctx context.Context, code string) (*Promocode, error) {
	row := r.db.QueryRowContext(ctx,
		"SELECT expires_at, COALESCE(only_new, false), current_uses, max_uses, promo_type, reward_value, tariff_ids FROM promocodes WHERE code = $1 FOR UPDATE",
		code,
	)
	var p Promocode
	p.Code = code
	if err := row.Scan(&p.ExpiresAt, &p.OnlyNew, &p.CurrentUses, &p.MaxUses, &p.PromoType, &p.RewardValue, pq.Array(&p.TariffIDs)); err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *promocodeRepo) IsUsedByUser(ctx context.Context, userID uuid.UUID, code string) (bool, error) {
	var used bool
	err := r.db.QueryRowContext(ctx,
		"SELECT EXISTS(SELECT 1 FROM user_promocodes WHERE user_id = $1 AND code = $2)",
		userID, code,
	).Scan(&used)
	return used, err
}

func (r *promocodeRepo) IncrementAndGetReward(ctx context.Context, code string) (string, float64, error) {
	var pType string
	var val float64
	err := r.db.QueryRowContext(ctx,
		"UPDATE promocodes SET current_uses = current_uses + 1 WHERE code = $1 RETURNING promo_type, reward_value",
		code,
	).Scan(&pType, &val)
	return pType, val, err
}

func (r *promocodeRepo) RecordUserUsage(ctx context.Context, userID uuid.UUID, code string) error {
	_, err := r.db.ExecContext(ctx,
		"INSERT INTO user_promocodes (user_id, code, activated_at) VALUES ($1, $2, $3)",
		userID, code, time.Now().UTC(),
	)
	return err
}

// SEC-18: Метод компенсации для отката активации при сбое сети (VPN API)
func (r *promocodeRepo) RollbackUsage(ctx context.Context, userID uuid.UUID, code string) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM user_promocodes WHERE user_id = $1 AND code = $2", userID, code)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, "UPDATE promocodes SET current_uses = current_uses - 1 WHERE code = $1", code)
	return err
}

func (r *promocodeRepo) Create(ctx context.Context, promo *Promocode) error {
	ids := promo.TariffIDs
	if ids == nil {
		ids = []string{}
	}
	_, err := r.db.ExecContext(ctx,
		"INSERT INTO promocodes (code, promo_type, reward_value, max_uses, current_uses, expires_at, only_new, tariff_ids) VALUES ($1, $2, $3, $4, 0, $5, $6, $7)",
		promo.Code, promo.PromoType, promo.RewardValue, promo.MaxUses, promo.ExpiresAt, promo.OnlyNew, pq.Array(ids),
	)
	return err
}

func (r *promocodeRepo) ListAll(ctx context.Context) ([]Promocode, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT code, promo_type, reward_value, current_uses, max_uses, expires_at, COALESCE(only_new, false), tariff_ids FROM promocodes ORDER BY expires_at DESC NULLS LAST")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Promocode
	for rows.Next() {
		var p Promocode
		if err := rows.Scan(&p.Code, &p.PromoType, &p.RewardValue, &p.CurrentUses, &p.MaxUses, &p.ExpiresAt, &p.OnlyNew, pq.Array(&p.TariffIDs)); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (r *promocodeRepo) Delete(ctx context.Context, code string) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM promocodes WHERE code = $1", code)
	return err
}
