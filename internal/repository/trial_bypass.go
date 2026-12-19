package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/utils"
)

func (r *Repository) ValidateTrialBypass(ctx context.Context, bytes int64) error {
	if bytes == 0 {
		return nil
	}
	if bytes < 0 || bytes > 1000000000000 {
		return fmt.Errorf("invalid trial traffic allowance")
	}
	config, err := r.Bypass.Config(ctx)
	if err != nil {
		return err
	}
	if !config.Enabled || len(config.SquadIDs) == 0 {
		return &TrialConfigurationError{"Для пробного обходного трафика включите «Обход» и выберите его группы серверов в разделе «Тарифы», либо установите 0 ГБ в настройках регистрации."}
	}
	return nil
}

// The permanent grant marker and balance change commit together, independently of
// panel availability. Payments keep their own immutable grants and are never fabricated.
func (r *Repository) GrantInitialTrialBypass(ctx context.Context, id uuid.UUID, bytes int64) (bool, error) {
	if bytes <= 0 || bytes > 1000000000000 {
		return false, fmt.Errorf("invalid trial traffic allowance")
	}
	needsSync := false
	err := r.WithTx(ctx, func(tx *Repository) error {
		user, err := tx.User.GetUserForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if user.TariffID.Valid || !user.IsActive || !user.ExpireAt.Valid || !user.ExpireAt.Time.After(time.Now()) {
			return nil
		}
		paid, err := tx.HasPaidAccess(ctx, id)
		if err != nil || paid {
			return err
		}
		var activated bool
		if err := tx.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM user_benefits WHERE user_id=$1 AND benefit_type='initial_trial')`, id).Scan(&activated); err != nil {
			return err
		}
		if !activated {
			return nil
		}
		if err := tx.ValidateTrialBypass(ctx, bytes); err != nil {
			return err
		}
		if err := tx.Bypass.EnsureAccount(ctx, id, utils.RandString(16)); err != nil {
			return err
		}
		result, err := tx.db.ExecContext(ctx, `INSERT INTO trial_bypass_grants(user_id,traffic_bytes) VALUES($1,$2) ON CONFLICT(user_id) DO NOTHING`, id, bytes)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		needsSync = true
		if n == 0 {
			return nil
		}
		if _, err := tx.db.ExecContext(ctx, `UPDATE bypass_accounts SET purchased_bytes=purchased_bytes+$2,dirty=TRUE WHERE user_id=$1`, id, bytes); err != nil {
			return err
		}
		if _, err := tx.db.ExecContext(ctx, `UPDATE bypass_exhaustion_notifications SET cancelled_at=NOW() WHERE user_id=$1 AND sent_at IS NULL AND cancelled_at IS NULL`, id); err != nil {
			return err
		}
		return tx.User.LogAction(ctx, id, "trial_bypass_granted", fmt.Sprintf("Пробный доступ: начислено %d ГБ обходного трафика", bytes/1000000000))
	})
	return needsSync, err
}
