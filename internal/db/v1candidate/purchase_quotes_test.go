package v1candidate

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"testing"
	"time"
)

func TestPurchaseQuotesSQLCommonChannelsExactImmutableAndRevision(t *testing.T) {
	db, d, c, _, a := periodFixture(t)
	reads, err := NewOrderReads(a, d)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT revision FROM users WHERE id=$1`, c.OwnerID).Scan(&revision))
	selection := orderdto.Request{SchemaVersion: 1, OwnerRef: c.OwnerID, Kind: "ordinary_period", ProductRef: c.OfferID, Quantity: 5, Currency: "RUB", Revision: revision}
	ctx := orderReadOwner(c.OwnerID)
	web, err := quotes.Select(ctx, c.OwnerID, "web", selection, "")
	require.NoError(t, err)
	mini, err := quotes.Select(ctx, c.OwnerID, "miniapp", selection, "")
	require.NoError(t, err)
	require.NotEqual(t, web.ID, mini.ID)
	require.Equal(t, web.Purchased, mini.Purchased)
	require.Equal(t, web.AmountMinor, mini.AmountMinor)
	require.Equal(t, web.ValidUntil, mini.ValidUntil)
	require.Equal(t, "draft", mini.Status)
	require.Equal(t, []string{"view", "pay"}, mini.AllowedActions)
	require.EqualValues(t, 307, web.AmountMinor) //101 +2 seats×103; backend exact kopecks.
	raw, err := json.Marshal(web)
	require.NoError(t, err)
	for _, secret := range []string{"squad_uuids", "merchant", "recovery_context", "psp_evidence_ref"} {
		require.NotContains(t, string(raw), secret)
	}
	exec(t, db, `UPDATE tariffs SET base_price_minor=999,revision=revision+1`)
	saved, err := reads.Read(ctx, c.OwnerID, web.ID)
	require.NoError(t, err)
	require.Equal(t, web, saved)
	exec(t, db, `UPDATE users SET revision=revision+1 WHERE id=$1`, c.OwnerID)
	_, err = quotes.Select(ctx, c.OwnerID, "web", selection, "")
	require.ErrorIs(t, err, orderdraft.ErrAccountChanged)
	_, err = quotes.Select(context.Background(), c.OwnerID, "web", selection, "")
	require.ErrorIs(t, err, actor.ErrForbidden)
	_, err = quotes.Select(orderReadOwner(userB), c.OwnerID, "miniapp", selection, "")
	require.ErrorIs(t, err, actor.ErrForbidden)
	var count int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM payment_attempts)+(SELECT count(*) FROM financial_events)+(SELECT count(*) FROM access_periods)`).Scan(&count))
	require.Zero(t, count)
}
func TestPurchaseQuotesSQLAddonExactRemainderAndBypassUnits(t *testing.T) {
	db, d, a, c, addon, now := addonDraftFixture(t)
	*now = now.Add(12 * time.Hour)
	reads, err := NewOrderReads(a, d)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT revision FROM users WHERE id=$1`, c.OwnerID).Scan(&revision))
	request := orderdto.Request{SchemaVersion: 1, OwnerRef: c.OwnerID, Kind: "device_extension", ProductRef: addon.PeriodID, Quantity: 1, Currency: "RUB", Revision: revision}
	first, err := quotes.Select(orderReadOwner(c.OwnerID), c.OwnerID, "web", request, "")
	require.NoError(t, err)
	second, err := quotes.Select(orderReadOwner(c.OwnerID), c.OwnerID, "miniapp", request, "")
	require.NoError(t, err)
	require.Equal(t, first.Purchased, second.Purchased)
	require.EqualValues(t, 52, first.AmountMinor)
	require.Equal(t, *now, *first.Purchased.QuotedStart)
	require.Equal(t, 12*time.Hour, first.Purchased.QuotedEnd.Sub(*first.Purchased.QuotedStart))
	seedBypassPackage(t, db, 101)
	request.Kind = "bypass_pack"
	request.ProductRef = id(90)
	request.Quantity = 2
	_, err = quotes.Select(orderReadOwner(c.OwnerID), c.OwnerID, "web", request, "")
	require.ErrorIs(t, err, orderdraft.ErrInvalid)
	request.Quantity = 1
	pack, err := quotes.Select(orderReadOwner(c.OwnerID), c.OwnerID, "miniapp", request, "")
	require.NoError(t, err)
	require.EqualValues(t, 101, pack.AmountMinor)
	require.EqualValues(t, 10_000_000_000, pack.Purchased.Bytes)
	// Revision is checked again under each writer's account lock, not only at HTTP.
	exec(t, db, `UPDATE users SET revision=revision+1 WHERE id=$1`, c.OwnerID)
	_, err = quotes.Select(orderReadOwner(c.OwnerID), c.OwnerID, "web", request, "")
	require.ErrorIs(t, err, orderdraft.ErrAccountChanged)
	request.Kind = "device_extension"
	request.ProductRef = addon.PeriodID
	_, err = quotes.Select(orderReadOwner(c.OwnerID), c.OwnerID, "web", request, "")
	require.ErrorIs(t, err, orderdraft.ErrAccountChanged)
}
