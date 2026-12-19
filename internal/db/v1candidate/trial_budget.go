package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"time"
)

var ErrTrialBudgetUnavailable = errors.New("Бесплатная выдача временно недоступна. Регистрация и поддержка доступны.")
var ErrTrialBudgetExhausted = errors.New("Дневной лимит бесплатной выдачи исчерпан. Регистрация и поддержка доступны.")

// An additional explicit authority is required: ordinary benefit configuration
// permission alone cannot approve monetary reservations or start a programme.
type TrialBudgetConfigurationAuthority interface {
	AuthorizeTrialBudgetConfiguration(context.Context, *sql.Tx, actor.Principal, TrialBudgetConfiguration) error
}

// These are explicit approved RUB-minor reservation terms, not inferred prices,
// measured actual cash loss, or fee/cost rounding defaults. No policy is seeded.
type TrialBudgetConfiguration struct {
	Enabled                                                    bool
	ApprovalRef, PolicyHash                                    string
	TrialDays                                                  int64
	LossPerGrantMinor, DailyLossLimitMinor, DailyIssuanceLimit *int64
}

func (r *BenefitRuntime) ConfigureTrialBudget(ctx context.Context, command, reason string, expected int64, c TrialBudgetConfiguration) error {
	if expected < 0 || expected == 9223372036854775807 || !safeEvidenceRef.MatchString(c.ApprovalRef) || len(c.PolicyHash) != 64 || c.TrialDays < 1 || c.TrialDays > 3650 || c.LossPerGrantMinor == nil || c.DailyLossLimitMinor == nil || c.DailyIssuanceLimit == nil || *c.LossPerGrantMinor < 0 || *c.DailyLossLimitMinor < 0 || *c.DailyIssuanceLimit < 0 {
		return ErrTrialBudgetUnavailable
	}
	charge, loss, issuance := *c.LossPerGrantMinor, *c.DailyLossLimitMinor, *c.DailyIssuanceLimit
	c.LossPerGrantMinor, c.DailyLossLimitMinor, c.DailyIssuanceLimit = &charge, &loss, &issuance
	authority, ok := r.authority.(TrialBudgetConfigurationAuthority)
	if !ok {
		return actor.ErrForbidden
	}
	return r.configure(ctx, command, reason, "trial_budget_configured", map[string]any{"expected_revision": expected, "budget": c}, func(tx *sql.Tx, at time.Time) error {
		if err := authority.AuthorizeTrialBudgetConfiguration(ctx, tx, actor.FromContext(ctx), c); err != nil {
			return err
		}
		configured, err := readBenefitConfiguration(ctx, tx)
		if err != nil {
			return err
		}
		policy, err := catalog.NewPolicy(configured.Policy)
		if err != nil {
			return err
		}
		if policy.Hash() != c.PolicyHash || configured.TrialDays != c.TrialDays {
			return ErrTrialBudgetUnavailable
		}
		var result sql.Result
		if expected == 0 {
			result, err = tx.ExecContext(ctx, `INSERT INTO trial_budget_policy(singleton,revision,enabled,approval_ref,policy_hash,trial_days,loss_per_grant_minor,daily_loss_limit_minor,daily_issuance_limit) VALUES(true,1,$1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, c.Enabled, c.ApprovalRef, c.PolicyHash, c.TrialDays, c.LossPerGrantMinor, c.DailyLossLimitMinor, c.DailyIssuanceLimit)
		} else {
			result, err = tx.ExecContext(ctx, `UPDATE trial_budget_policy SET revision=revision+1,enabled=$2,approval_ref=$3,policy_hash=$4,trial_days=$5,loss_per_grant_minor=$6,daily_loss_limit_minor=$7,daily_issuance_limit=$8 WHERE singleton AND revision=$1`, expected, c.Enabled, c.ApprovalRef, c.PolicyHash, c.TrialDays, c.LossPerGrantMinor, c.DailyLossLimitMinor, c.DailyIssuanceLimit)
		}
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrSalesRevision
		}
		return nil
	})
}

func (r *BenefitRuntime) reserveTrialBudget(ctx context.Context, tx *sql.Tx, q BenefitRequest, approved ApprovedBenefit, old *PeriodTerms) error {
	policy, err := catalog.NewPolicy(approved.Policy)
	if err != nil {
		return err
	}
	if old != nil {
		var matched bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM trial_budget_reservations WHERE user_id=$1 AND policy_hash=$2 AND trial_days=$3 AND source_ref=$4)`, q.OwnerID, policy.Hash(), approved.Days, old.Period.Source.Ref).Scan(&matched)
		if err != nil {
			return err
		}
		if !matched {
			return ErrTrialBudgetUnavailable
		}
		return nil
	}
	if q.sampledAt.IsZero() {
		return ErrTrialBudgetUnavailable
	}
	var c TrialBudgetConfiguration
	var revision int64
	err = tx.QueryRowContext(ctx, `SELECT revision,enabled,approval_ref,policy_hash,trial_days,loss_per_grant_minor,daily_loss_limit_minor,daily_issuance_limit FROM trial_budget_policy WHERE singleton FOR SHARE`).Scan(&revision, &c.Enabled, &c.ApprovalRef, &c.PolicyHash, &c.TrialDays, &c.LossPerGrantMinor, &c.DailyLossLimitMinor, &c.DailyIssuanceLimit)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrTrialBudgetUnavailable
	}
	if err != nil {
		return err
	}
	if !c.Enabled || c.PolicyHash != policy.Hash() || c.TrialDays != approved.Days {
		return ErrTrialBudgetUnavailable
	}
	var verified bool
	if err = tx.QueryRowContext(ctx, `SELECT verified_email IS NOT NULL OR telegram_id IS NOT NULL FROM users WHERE id=$1`, q.OwnerID).Scan(&verified); err != nil {
		return err
	}
	if !verified {
		return ErrTrialBudgetUnavailable
	}
	day := q.sampledAt.UTC().Format("2006-01-02")
	if _, err = tx.ExecContext(ctx, `INSERT INTO trial_budget_days(utc_day,loss_reserved_minor,grants) VALUES($1,0,0) ON CONFLICT DO NOTHING`, day); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE trial_budget_days SET loss_reserved_minor=loss_reserved_minor+$2::bigint,grants=grants+1 WHERE utc_day=$1::date AND loss_reserved_minor<=$3::bigint-$2::bigint AND grants<$4::bigint`, day, c.LossPerGrantMinor, c.DailyLossLimitMinor, c.DailyIssuanceLimit)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrTrialBudgetExhausted
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO trial_budget_reservations(user_id,utc_day,policy_revision,policy_snapshot,policy_hash,trial_days,loss_minor,reserved_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, q.OwnerID, day, revision, string(raw), c.PolicyHash, c.TrialDays, c.LossPerGrantMinor, q.sampledAt.UTC())
	return err
}

// Private aggregate observation: no account/identity/session/URL fields.
// Missing policy returns unavailable, not healthy zero or an unlimited default.
type TrialBudgetView struct {
	Enabled                                                                    bool
	PolicyRevision, LossPerGrantMinor, DailyLossLimitMinor, DailyIssuanceLimit int64
	ReservedLossMinor, Grants                                                  int64
	UTCDay                                                                     string
}

func (r *BenefitRuntime) ReadTrialBudget(ctx context.Context) (TrialBudgetView, error) {
	var out TrialBudgetView
	tx, err := r.a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	at, err := r.a.transactionTime(ctx, tx)
	if err != nil {
		return out, err
	}
	out.UTCDay = at.UTC().Format("2006-01-02")
	err = tx.QueryRowContext(ctx, `SELECT p.enabled,p.revision,p.loss_per_grant_minor,p.daily_loss_limit_minor,p.daily_issuance_limit,COALESCE(d.loss_reserved_minor,0),COALESCE(d.grants,0) FROM trial_budget_policy p LEFT JOIN trial_budget_days d ON d.utc_day=$1 WHERE p.singleton`, out.UTCDay).Scan(&out.Enabled, &out.PolicyRevision, &out.LossPerGrantMinor, &out.DailyLossLimitMinor, &out.DailyIssuanceLimit, &out.ReservedLossMinor, &out.Grants)
	if errors.Is(err, sql.ErrNoRows) {
		return TrialBudgetView{}, ErrTrialBudgetUnavailable
	}
	if err != nil {
		return TrialBudgetView{}, err
	}
	return out, tx.Commit()
}
