package v1candidate

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
)

// Confirmed money is synthetic fixture data. Actual refunds remain prohibited.
func TestRefundBenefitSQLConfirmedMoneyCannotPauseWithoutOperatorDecision(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	_, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 0, "refund_policy_open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	before, err := f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	require.True(t, plannedQuota(t, f).Native.Enabled)
	event := seedBenefitRefund(t, f.db, f.bypassOrder, f.owner, 9950, 0)
	exec(t, f.db, `UPDATE orders SET status='refunded' WHERE id=$1`, f.bypassOrder)
	after, err := f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	require.Equal(t, before.Expiry, after.Expiry)
	require.Equal(t, before.Devices, after.Devices)
	require.True(t, plannedQuota(t, f).Native.Enabled, "confirmed refund alone cannot disable the paid bypass")
	// A normal accounting close/reopen must not turn an unresolved money fact
	// into an implicit administrator decision on restart/top-up.
	require.NoError(t, f.s.RequestCounterClose(ctx, f.owner))
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 0, 0, 10_000_000_000, "refund_policy_closed"), true)
	require.NoError(t, err)
	_, err = f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 1, 0, 0, 10_000_000_000, "refund_policy_reopen"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	require.True(t, plannedQuota(t, f).Native.Enabled)
	var credit, used int64
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes,billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&credit, &used))
	require.EqualValues(t, 10_000_000_000, credit)
	require.Zero(t, used)
	store, err := NewRefundBenefits(f.s.a, refundBenefitFixtureAuthority{})
	require.NoError(t, err)
	command := RefundBenefitCommand{OwnerID: f.owner, OrderID: f.bypassOrder, RefundEventID: event, Reason: "fixture_explicit_refund_withdrawal"}
	moderator := actor.WithContext(ctx, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "fixture-moderator", Role: "moderator"})
	_, err = store.Apply(moderator, command)
	require.ErrorIs(t, err, actor.ErrForbidden)
	require.True(t, plannedQuota(t, f).Native.Enabled)
	_, err = store.Apply(salesOwner(*f.now), command)
	require.ErrorIs(t, err, ErrRefundResolution)
	require.False(t, plannedQuota(t, f).Native.Enabled, "explicit authorized withdrawal still closes through the durable counter barrier")
}
