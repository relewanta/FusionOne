package r1profile

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/nativepanel"
	"remnawave-fusion/internal/testutil"
)

// Real opt-in stock reset on a newly created isolated identity only.
func verifyOwnedQuotaReset(t *testing.T, ctx context.Context, f testutil.R1DeviceFixture, started *Startup, token string, scopes []ownedNativeScope) {
	t.Helper()
	type balance struct{ Credit, Used, Raw, Epoch, Grants int64 }
	read := func() balance {
		t.Helper()
		var b balance
		require.NoError(t, f.DB.QueryRow(`SELECT credited_bytes,billable_used_bytes,raw_highwater,counter_epoch,(SELECT count(*) FROM bypass_grants WHERE user_id=$1) FROM bypass_accounts WHERE user_id=$1`, f.Owner).Scan(&b.Credit, &b.Used, &b.Raw, &b.Epoch, &b.Grants))
		require.EqualValues(t, 10_000_000_000, b.Credit)
		require.EqualValues(t, 1, b.Grants)
		return b
	}
	runUntil := func(end time.Time) {
		t.Helper()
		for time.Now().Before(end) {
			require.NoError(t, started.scheduler.RunR1Once(ctx))
			select {
			case <-ctx.Done():
				t.Fatal("owned reset deadline")
			case <-time.After(5 * time.Second):
			}
		}
	}
	var target v1candidate.QuotaReadTarget
	require.NoError(t, f.DB.QueryRow(`SELECT a.user_id,r.id,r.epoch,a.quota_generation,s.restore_epoch,r.remote_ref FROM bypass_accounts a JOIN remote_identities r ON r.id=a.remote_identity CROSS JOIN security_recovery_state s WHERE a.user_id=$1`, f.Owner).Scan(&target.Scope.OwnerID, &target.Scope.IdentityID, &target.Scope.IdentityEpoch, &target.Scope.Generation, &target.Scope.RestoreEpoch, &target.RemoteRef))
	binding, bindErr := nativepanel.ProvisionedBinding(entitlement.FeedIdentity{ID: target.Scope.IdentityID, Epoch: target.Scope.IdentityEpoch, Mode: "bypass", RemoteRef: target.RemoteRef})
	require.NoError(t, bindErr)
	target.RemoteRef = strconv.Itoa(binding.ID)
	source, err := v1candidate.NewStockQuotaSource(authorizedPanelBase(), &http.Client{Timeout: 5 * time.Second}, func(context.Context) (string, error) { return token, nil }, func(_ context.Context, target v1candidate.QuotaReadTarget) (v1candidate.RemnawaveCounterIdentity, error) {
		return v1candidate.RemnawaveCounterIdentity{ID: int64(binding.ID), Username: binding.Username}, nil
	}, func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }, v1candidate.StockObservationKind)
	require.NoError(t, err)
	var delayed v1candidate.QuotaObservation
	verifyReset := func(expired balance, stopped func(time.Time) time.Time) {
		// Reset only the new owned test identity, using the vendor API. Its lowered
		// period counter is an unresolved discontinuity, never a new purchase.
		client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		lookup, err := http.NewRequestWithContext(ctx, "GET", authorizedPanelBase()+"/api/users/by-username/"+scopes[1].Name, nil)
		require.NoError(t, err)
		lookup.Header.Set("Authorization", "Bearer "+token)
		response, err := client.Do(lookup)
		require.NoError(t, err)
		require.Equal(t, 200, response.StatusCode)
		var user struct {
			Response struct {
				ID                         int64
				Username, Description, Tag string
			}
		}
		err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&user)
		response.Body.Close()
		require.NoError(t, err)
		require.True(t, user.Response.Username == scopes[1].Name && user.Response.Description == scopes[1].Marker && user.Response.Tag == "FUSION_R1_TEST")
		require.Positive(t, user.Response.ID)
		reset, err := http.NewRequestWithContext(ctx, "POST", authorizedPanelBase()+"/api/users/"+strconv.FormatInt(user.Response.ID, 10)+"/actions/reset-traffic", nil)
		require.NoError(t, err)
		reset.Header.Set("Authorization", "Bearer "+token)
		var paidEnd time.Time
		require.NoError(t, f.DB.QueryRow(`SELECT ends_at FROM access_periods WHERE id=$1`, f.Period).Scan(&paidEnd))
		resetAt := time.Now()
		response, err = client.Do(reset)
		require.NoError(t, err)
		response.Body.Close()
		require.Equal(t, 200, response.StatusCode)
		require.Eventually(t, func() bool {
			_ = started.scheduler.RunR1Once(ctx)
			var state string
			require.NoError(t, f.DB.QueryRow(`SELECT applied_state FROM bypass_accounts WHERE user_id=$1`, f.Owner).Scan(&state))
			return state == "unknown"
		}, 40*time.Second, 5*time.Second, "actual counter reset must close access for resolution")
		runUntil(time.Now().Add(5 * time.Second))
		stoppedAt := stopped(resetAt)
		require.True(t, stoppedAt.Before(paidEnd), "counter reset must stop the stream before subscription expiry")
		var retainedEnd time.Time
		require.NoError(t, f.DB.QueryRow(`SELECT ends_at FROM access_periods WHERE id=$1`, f.Period).Scan(&retainedEnd))
		require.Equal(t, paidEnd, retainedEnd, "reset must not shorten the paid source")
		afterReset := read()
		started.auth.quota.SetCounterAuthority(source)
		_, staleErr := started.auth.quota.ObserveCounter(ctx, delayed, false)
		require.ErrorIs(t, staleErr, v1candidate.ErrCounterStale, "authentic pre-reset response must not heal newer unknown state")
		require.Equal(t, afterReset, read(), "late native sample cannot erase usage or mint a new grant")
		require.True(t, ownedNativeDisabled(ctx, token, scopes[1]), "late response must not restore native access")
		t.Log("actual pre-reset authenticated Panel sample replay rejected after reset; balance and disabled access unchanged: PASS")

		require.GreaterOrEqual(t, afterReset.Used, expired.Used, "native reset cannot erase previously billed usage")
		require.GreaterOrEqual(t, afterReset.Raw, expired.Raw, "reset cannot erase the canonical raw highwater")
		require.Equal(t, expired.Epoch, afterReset.Epoch, "unknown reset cannot impersonate a sanctioned epoch")
		t.Logf("actual stock reset -> unknown and stream EOF before paid expiry: lag_ms=%d used_before=%d used_after=%d epoch=%d grants=%d; paid end unchanged: PASS", stoppedAt.Sub(resetAt).Milliseconds(), expired.Used, afterReset.Used, afterReset.Epoch, afterReset.Grants)

	}

	stopped := startOwnedStreamProbe(t, ctx, token, scopes[1], 8443)
	runUntil(time.Now().Add(35 * time.Second))
	prior := read()
	require.Positive(t, prior.Used)
	delayed, err = source.Read(ctx, target)
	require.NoError(t, err)
	verifyReset(prior, stopped)
}
