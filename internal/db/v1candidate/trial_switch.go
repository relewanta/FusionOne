package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"remnawave-fusion/internal/domain/catalog"
	"time"
)

// SetTrialEnabled preserves approved terms and requires an approved budget to enable.
func (r *BenefitRuntime) SetTrialEnabled(ctx context.Context, command, reason string, enabled bool, revision int64) error {
	return r.configure(ctx, command, reason, "trial_switch_changed", map[string]any{"enabled": enabled, "revision": revision}, func(tx *sql.Tx, _ time.Time) error {
		var c BenefitConfiguration
		var current int64
		var raw []byte
		if err := tx.QueryRowContext(ctx, `SELECT revision,legal_version,trial_enabled,trial_days,ordinary_policy FROM benefit_configuration WHERE singleton FOR UPDATE`).Scan(&current, &c.LegalVersion, &c.TrialEnabled, &c.TrialDays, &raw); err != nil {
			return ErrTrialBudgetUnavailable
		}
		if current != revision {
			return ErrSalesRevision
		}
		if err := json.Unmarshal(raw, &c.Policy); err != nil {
			return err
		}
		policy, err := catalog.NewPolicy(c.Policy)
		if err != nil {
			return err
		}
		if enabled {
			var approved bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM trial_budget_policy WHERE singleton AND enabled AND trial_days=$1 AND policy_hash=$2)`, c.TrialDays, policy.Hash()).Scan(&approved); err != nil {
				return err
			}
			if !approved || c.TrialDays < 1 {
				return ErrTrialBudgetUnavailable
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE benefit_configuration SET trial_enabled=$1,revision=revision+1 WHERE singleton`, enabled); err != nil {
			return err
		}
		if !enabled {
			_, err := tx.ExecContext(ctx, `UPDATE benefit_trials SET state='cancelled' WHERE state='pending'`)
			return err
		}
		return nil
	})
}
