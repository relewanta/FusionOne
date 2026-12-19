package v1candidate

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"testing"
	"time"
)

func TestActivationSummarySQLStagesBoundariesRetriesAndPrivacy(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	paidPeriodSource(t, db, d, c, *now, 69001)
	ops, owner, _ := financeFixture(t, db, d, a, now)
	// Explicit times put facts exactly on boundaries; they are synthetic source
	// records, not client analytics or actual financial operations.
	exec(t, db, `UPDATE users SET created_at=$1 WHERE id=$2`, *now, c.OwnerID)
	exec(t, db, `INSERT INTO benefit_consents(user_id,version,source,accepted_at) VALUES($1,'v1','web',$2),($1,'v2','miniapp',$2)`, c.OwnerID, *now)
	from, to := now.Add(-2*time.Second), now.Add(time.Microsecond)
	v, err := ops.Activation(owner, from.In(time.FixedZone("fixture", 10800)), to)
	require.NoError(t, err)
	require.Equal(t, "1", v.SignupAccounts)
	require.Equal(t, "1", v.ConsentAccounts)
	require.Equal(t, "1", v.CheckoutOrders)
	require.Equal(t, "1", v.PaidOrders)
	require.Equal(t, "0", v.FirstProvisionedPeriods)
	require.Equal(t, "UNAVAILABLE", v.SourceAttribution)
	require.Nil(t, v.WorkingTunnelAccounts)
	require.Equal(t, "UNVERIFIED", v.WorkingTunnelEvidence)
	require.Len(t, v.CheckoutChannels, 4)
	require.Equal(t, "1", v.CheckoutChannels[0].Orders)
	require.Equal(t, time.UTC, v.From.Location())
	require.Equal(t, "UTC", v.Timezone)
	// Payment/fulfillment retries consume the same source; only real provisioning
	// confirmation changes its stage, never the number of paid events.
	current, err := a.AllocatePaid(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	_, err = a.AllocatePaid(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	current, err = a.ConfirmActivation(t.Context(), boundary(current, *now))
	require.NoError(t, err)
	_, err = a.ConfirmActivation(t.Context(), boundary(current, *now))
	require.NoError(t, err)
	after, err := ops.Activation(owner, from, to)
	require.NoError(t, err)
	require.Equal(t, "1", after.PaidOrders)
	require.Equal(t, "1", after.CheckoutOrders)
	require.Equal(t, "1", after.FirstProvisionedPeriods)
	require.Nil(t, after.WorkingTunnelAccounts)
	// Lower bound included, upper excluded, separately for cash and signup/consent.
	cashBefore, err := ops.Activation(owner, from.Add(-time.Second), from)
	require.NoError(t, err)
	require.Equal(t, "0", cashBefore.PaidOrders)
	cashAt, err := ops.Activation(owner, from, from.Add(time.Microsecond))
	require.NoError(t, err)
	require.Equal(t, "1", cashAt.PaidOrders)
	at, err := ops.Activation(owner, *now, to)
	require.NoError(t, err)
	require.Equal(t, "1", at.SignupAccounts)
	require.Equal(t, "1", at.ConsentAccounts)
	require.Equal(t, "0", at.PaidOrders)
	before, err := ops.Activation(owner, from, *now)
	require.NoError(t, err)
	require.Equal(t, "0", before.SignupAccounts)
	require.Equal(t, "0", before.ConsentAccounts)
	require.Equal(t, "0", before.FirstProvisionedPeriods)
	// Export is aggregate-only: no identifiers, email, raw URL, keys or third-party SDK.
	raw, err := json.Marshal(after)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	require.Len(t, fields, 16)
	for _, secret := range []string{c.OwnerID, c.ID, "@", "http://", "https://", "token", "password"} {
		require.NotContains(t, string(raw), secret)
	}
}
func TestActivationSummarySQLCurrentOwnerAndInvalidIntervals(t *testing.T) {
	db, d, _, now, a := periodFixture(t)
	ops, owner, guard := financeFixture(t, db, d, a, now)
	_, err := ops.Activation(context.Background(), now.Add(-time.Second), *now)
	require.ErrorIs(t, err, actor.ErrForbidden)
	for _, span := range [][2]time.Time{{{}, *now}, {*now, *now}, {now.Add(time.Second), *now}, {now.Add(-time.Second + time.Nanosecond), *now}} {
		_, err = ops.Activation(owner, span[0], span[1])
		require.Error(t, err)
	}
	guard.revoked = true
	_, err = ops.Activation(owner, now.Add(-time.Second), *now)
	require.ErrorIs(t, err, actor.ErrForbidden)
}
