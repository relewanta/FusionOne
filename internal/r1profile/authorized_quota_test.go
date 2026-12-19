package r1profile

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/testutil"
)

// The controller creates every vendor service and identity from scratch. Paid
// sources are synthetic; counters and the two VLESS streams are actual stock
// Node observations. Exact GB arithmetic/epoch/LIMITED boundaries retain their
// separate deterministic SQL coverage; measured wire bytes include framing.
func verifyOwnedQuotaCarry(t *testing.T, ctx context.Context, f testutil.R1DeviceFixture, started *Startup, drafts *v1candidate.DraftStore, ledger *v1candidate.QuotaStore, source, token string, scopes []ownedNativeScope) {
	t.Helper()
	type balance struct{ Credit, Used, Raw, Epoch, Grants int64 }
	read := func() balance {
		t.Helper()
		var b balance
		require.NoError(t, f.DB.QueryRow(`SELECT credited_bytes,billable_used_bytes,raw_highwater,counter_epoch,(SELECT count(*) FROM bypass_grants WHERE user_id=$1) FROM bypass_accounts WHERE user_id=$1`, f.Owner).Scan(&b.Credit, &b.Used, &b.Raw, &b.Epoch, &b.Grants))
		require.EqualValues(t, 10_000_000_000, b.Credit)
		require.EqualValues(t, 1, b.Grants)
		require.GreaterOrEqual(t, b.Used, int64(0))
		return b
	}
	runUntil := func(until time.Time) {
		t.Helper()
		for time.Now().Before(until) {
			require.NoError(t, started.scheduler.RunR1Once(ctx))
			select {
			case <-ctx.Done():
				t.Fatal("owned quota deadline")
			case <-time.After(5 * time.Second):
			}
		}
	}
	stopOrdinary := startOwnedStreamProbe(t, ctx, token, scopes[0], 7443)
	runUntil(time.Now().Add(35 * time.Second))
	require.Zero(t, read().Used, "actual ordinary traffic must not debit bypass")
	t.Log("actual ordinary VLESS bytes leave bypass ledger unchanged: PASS")
	stopBypass := startOwnedStreamProbe(t, ctx, token, scopes[1], 8443)
	runUntil(time.Now().Add(40 * time.Second))
	before := read()
	require.Positive(t, before.Used, "actual stock bypass bytes must reach canonical ledger")
	require.Less(t, before.Used, int64(1_000_000), "bounded synthetic sink only")
	require.GreaterOrEqual(t, before.Raw, before.Used)
	var end time.Time
	require.NoError(t, f.DB.QueryRow(`SELECT ends_at FROM access_periods WHERE id=$1`, f.Period).Scan(&end))
	runUntil(end.Add(10 * time.Second))
	stopOrdinary(end)
	stopBypass(end)
	// Let the stock usage collector settle the final bytes before comparing the
	// retained baseline. A late tail must never be treated as a fresh zero counter.
	runUntil(time.Now().Add(35 * time.Second))
	expired := read()
	require.GreaterOrEqual(t, expired.Used, before.Used)
	var closed bool
	require.NoError(t, f.DB.QueryRow(`SELECT generation_closed FROM bypass_accounts WHERE user_id=$1`, f.Owner).Scan(&closed))
	require.False(t, closed, "expiry pauses access while the same generation accepts delayed pre-expiry bytes")
	for range 2 {
		_, err := ledger.GrantPaid(ctx, source, f.Owner)
		require.NoError(t, err)
	}
	require.Equal(t, expired, read(), "paid-source replay after expiry must preserve the same lot and usage")
	t.Logf("actual expiry stops both streams; retained bytes=%d used=%d epoch=%d; one grant after replay: PASS", expired.Credit-expired.Used, expired.Used, expired.Epoch)
	reader, err := v1candidate.NewCatalogReader(ctx, f.DB)
	require.NoError(t, err)
	// The owned fixture has a frozen paid source but deliberately no public
	// catalogue. Publish its exact original terms for this synthetic renewal.
	var raw []byte
	var digest string
	require.NoError(t, f.DB.QueryRow(`SELECT snapshot,snapshot_hash FROM orders WHERE id=$1 AND user_id=$2`, f.Order, f.Owner).Scan(&raw, &digest))
	original, err := orderdraft.Restore(raw, digest)
	require.NoError(t, err, "owned renewal uses the frozen quote snapshot")
	snapshot := original.Snapshot().Terms
	groups, err := json.Marshal(map[string]any{"squad_uuids": snapshot.Policy.SquadUUIDs})
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO product_policy VALUES($1,true,$2,$3,$4)`, snapshot.Policy.ID, snapshot.Policy.Revision, snapshot.Policy.IncludedDevices, string(groups))
	require.NoError(t, err)
	rate, err := json.Marshal(map[string]any{"rate_minor": snapshot.SeatRateMinor, "basis_seconds": snapshot.RateBasisSeconds, "psp_minimum_minor": snapshot.PSPMinimumMinor, "rounding_policy": snapshot.Rounding})
	require.NoError(t, err)
	offer := snapshot.OfferID
	_, err = f.DB.Exec(`INSERT INTO tariffs VALUES($1,$2,$3,$4,$5,$6,$7,'available',$8)`, offer, snapshot.Policy.ID, snapshot.DurationDays, snapshot.BaseMinor, snapshot.Policy.IncludedDevices, string(rate), snapshot.Currency, snapshot.OfferRevision)
	require.NoError(t, err)
	terms, err := reader.Select(ctx, offer)
	require.NoError(t, err)
	renewal, err := drafts.CreateOrdinary(ctx, v1candidate.DraftCommand{ID: uuid.NewString(), OwnerID: f.Owner, OfferID: offer, SelectedTermsHash: terms.Hash(), Devices: 3, Channel: "web"})
	require.NoError(t, err)
	seedCanonicalPaidJob(t, &canonicalAuthFixture{f: f, now: time.Now()}, orderdto.ReadView{Quote: orderdto.Quote{ID: renewal.ID, AmountMinor: renewal.Quote.Snapshot().AmountMinor}}, f.Owner)
	for range 2 {
		_, err = started.auth.allocator.AllocatePaid(ctx, renewal.ID, f.Owner)
		require.NoError(t, err)
	}
	var enabled bool
	renewedAt := time.Now()
	for !enabled && time.Since(renewedAt) < 180*time.Second {
		runUntil(time.Now().Add(5 * time.Second))
		require.NoError(t, f.DB.QueryRow(`SELECT desired_generation=applied_generation AND desired->'native'->>'enabled'='true' FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE r.user_id=$1 AND r.mode='bypass' AND r.state='current'`, f.Owner).Scan(&enabled))
	}
	require.Equal(t, expired, read(), "renewal and repeated synchronization must preserve the settled usage and credit")
	require.True(t, enabled)
	_ = startOwnedStreamProbe(t, ctx, token, scopes[1], 8443)
	t.Logf("actual renewal restores bypass VLESS: lag_ms=%d; identical retained balance/counter epoch; no second 10GB grant: PASS", time.Since(renewedAt).Milliseconds())
}
