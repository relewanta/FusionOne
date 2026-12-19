package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

type BenefitRepository interface {
	Grant(ctx context.Context, userID uuid.UUID, bType, reason string, days int) (int, error)
	RevokeByID(ctx context.Context, id int) error
}

type benefitRepo struct {
	db DBTX
}

func (r *benefitRepo) Grant(ctx context.Context, userID uuid.UUID, bType, reason string, days int) (int, error) {
	if bType == "initial_trial" {
		query := `
			INSERT INTO user_benefits (user_id, benefit_type, reason, days_added)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id) WHERE benefit_type = 'initial_trial' DO NOTHING
			RETURNING id`
		var id int
		err := r.db.QueryRowContext(ctx, query, userID, bType, reason, days).Scan(&id)
		if err != nil {
			if err == sql.ErrNoRows {
				return 0, nil // Конфликт сработал, ничего не вставили (уже выдано)
			}
			return 0, err
		}
		return id, nil
	}

	if strings.HasPrefix(bType, "automation:") {
		var id int
		err := r.db.QueryRowContext(ctx, `INSERT INTO user_benefits(user_id,benefit_type,reason,days_added) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING RETURNING id`, userID, bType, reason, days).Scan(&id)
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return id, err
	}

	query := `
		INSERT INTO user_benefits (user_id, benefit_type, reason, days_added)
		VALUES ($1, $2, $3, $4)
		RETURNING id`
	var id int
	err := r.db.QueryRowContext(ctx, query, userID, bType, reason, days).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func (r *benefitRepo) RevokeByID(ctx context.Context, id int) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM user_benefits WHERE id = $1", id)
	return err
}

// RevokeBenefitGrant compensates a failed panel sync only if the grant's state
// is still current. A concurrent purchase or grant must never be overwritten.
func (r *Repository) RevokeBenefitGrant(ctx context.Context, id int, original *User, grantedExpire time.Time, grantedDevices int) error {
	return r.WithTx(ctx, func(txRepo *Repository) error {
		res, err := txRepo.db.ExecContext(ctx,
			`UPDATE users SET expire_at = $1, devices_count = $2 WHERE id = $3 AND expire_at = $4 AND devices_count = $5`,
			original.ExpireAt, original.DevicesCount, original.ID, grantedExpire, grantedDevices)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("subscription changed concurrently; benefit retained for reconciliation")
		}
		return txRepo.Benefit.RevokeByID(ctx, id)
	})
}
