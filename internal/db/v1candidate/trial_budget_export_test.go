package v1candidate

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/catalog"
	"testing"
)

func SourceProfileTrialBudgetFixture(t *testing.T, r *BenefitRuntime, owner context.Context, policy catalog.ServerPolicy, days int64) {
	t.Helper()
	p, err := catalog.NewPolicy(policy)
	require.NoError(t, err)
	require.NoError(t, r.ConfigureTrialBudget(owner, uuid.NewString(), "synthetic_only_budget", 0, TrialBudgetConfiguration{Enabled: true, ApprovalRef: "synthetic-only-no-real-budget", PolicyHash: p.Hash(), TrialDays: days, LossPerGrantMinor: trialBudgetNumber(1), DailyLossLimitMinor: trialBudgetNumber(2), DailyIssuanceLimit: trialBudgetNumber(2)}))
}
