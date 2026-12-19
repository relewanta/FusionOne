package v1candidate

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
)

func TestOwnerOperationsSQLCanonicalRightsBoundedAndCurrentAuthority(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	paidPeriodSource(t, db, d, c, *now, 52001)
	first, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	_, err = a.ConfirmActivation(ctx, boundary(first, *now))
	require.NoError(t, err)
	next := c
	next.ID = id(52002)
	next.Devices = 6
	paidPeriodSource(t, db, d, next, *now, 52003)
	future, err := a.AllocatePaid(ctx, next.ID, c.OwnerID)
	require.NoError(t, err)
	sales, owner, guard := fixtureSales(t, db, now)
	seedOpenSalesFixture(t, db)
	exec(t, db, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'inbound_guard','observed_membership','inbound_drift',$2,$3)`, id(52005), `{"policy_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","state":"unknown","reason":"direct_panel_request_failed","observation_hash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`, *now)
	_, err = sales.Change(owner, SalesChange{ID: id(52004), Scope: "ordinary_period", Mode: "paused", Reason: "synthetic_pause", ExpectedRevision: 1})
	require.NoError(t, err)
	reads, err := NewOrderReads(a, d)
	require.NoError(t, err)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	view, err := ops.Read(owner, c.OwnerID, 1)
	require.NoError(t, err)
	require.Len(t, view.Orders, 1)
	require.Len(t, view.Sales, 4)
	require.Len(t, view.InboundEvents, 1)
	require.Equal(t, "direct_panel_request_failed", view.InboundEvents[0].Reason)
	require.EqualValues(t, view.Orders[0].AmountMinor, view.Orders[0].PaidMinor)
	require.Equal(t, "CONFIRMED", view.Orders[0].ProviderStatus)
	require.False(t, view.Orders[0].CreatedAt.IsZero(), "operations return the source order timestamp")
	require.Equal(t, first.ID, view.Conditions.Current.ID)
	require.Equal(t, future.ID, view.Conditions.NextPaid.ID)
	require.EqualValues(t, 6, view.Conditions.NextPaid.Devices)
	data, err := json.Marshal(view)
	require.NoError(t, err)
	for _, private := range []string{"merchant", "recovery_context", "payment_url", "squad_uuids", "policy_snapshot", "last_evidence"} {
		require.NotContains(t, string(data), private)
	}
	// A second operator request sees current canonical rights, never browser state.
	again, err := ops.Read(owner, c.OwnerID, 100)
	require.NoError(t, err)
	require.Len(t, again.Orders, 2)
	self, err := reads.Conditions(orderReadOwner(c.OwnerID), c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, self, *again.Conditions)
	_, err = ops.Read(owner, "", 0)
	require.Error(t, err)
	_, err = ops.Read(owner, "", 101)
	require.Error(t, err)
	_, err = ops.Read(owner, "invalid", 1)
	require.Error(t, err)
	moderator := actor.WithContext(owner, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "mod", Role: "moderator"})
	_, err = ops.Read(moderator, "", 1)
	require.ErrorIs(t, err, actor.ErrForbidden)
	_, err = ops.Read(orderReadOwner(c.OwnerID), c.OwnerID, 1)
	require.ErrorIs(t, err, actor.ErrForbidden)
	guard.revoked = true
	_, err = ops.Read(owner, c.OwnerID, 1)
	require.ErrorIs(t, err, actor.ErrForbidden)
}
