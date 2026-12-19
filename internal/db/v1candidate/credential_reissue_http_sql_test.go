package v1candidate

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCredentialReissueSQLHTTPPreservesQuotaExpiryDevicesAndOpensFreshBaseline(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	owner := salesOwner(*f.now)
	_, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 0, "replace_open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "replace_used"), false)
	require.NoError(t, err)
	before, err := f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	store, err := NewCredentialRevoke(f.q, &credentialFixtureAuthority{})
	require.NoError(t, err)
	var rev int64
	require.NoError(t, f.db.QueryRow(`SELECT revision FROM users WHERE id=$1`, f.owner).Scan(&rev))
	command := CredentialCommand{ID: id(33300), OwnerID: f.owner, Reason: "fixture_http_replace", ExpectedRevision: rev}
	require.NoError(t, store.Request(owner, command))
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "replace_settled"), true)
	require.NoError(t, err)
	require.NoError(t, store.Retire(owner, f.owner, command.ID))
	drainQuotaFixture(t, &f)
	var mu sync.Mutex
	users := map[string]map[string]any{}
	creates := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer synthetic-pipeline-only" {
			w.WriteHeader(401)
			return
		}
		var user map[string]any
		if r.Method == "POST" {
			require.NoError(t, json.NewDecoder(r.Body).Decode(&user))
			creates++
			user["id"] = 100 + creates
			users[user["username"].(string)] = user
		} else {
			user = users[strings.TrimPrefix(r.URL.Path, "/api/users/by-username/")]
			if user == nil {
				w.WriteHeader(404)
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"response": user})
	}))
	defer server.Close()
	provider, err := NewRemnawaveCredentialProvisioner(CredentialHTTPConfig{Origin: server.URL, Client: server.Client(), Token: func(context.Context) (string, error) { return "synthetic-pipeline-only", nil }, Now: func() time.Time { return *f.now }, DisabledTTL: time.Minute, Approve: func(context.Context, string) error { return nil }})
	require.NoError(t, err)
	store, err = store.WithProvisioner(provider)
	require.NoError(t, err)
	call, cancel := context.WithTimeout(owner, 5*time.Second)
	defer cancel()
	require.NoError(t, store.Reissue(call, f.owner, command.ID))
	mu.Lock()
	require.Equal(t, 2, creates)
	mu.Unlock()
	drainQuotaFixture(t, &f)
	var replacement string
	require.NoError(t, f.db.QueryRow(`SELECT id FROM remote_identities WHERE user_id=$1 AND mode='bypass' AND state='current'`, f.owner).Scan(&replacement))
	reads := 0
	f.s.SetCounterAuthority(&StockQuotaSource{read: func(_ context.Context, target QuotaReadTarget) (QuotaObservation, error) {
		reads++
		var v QuotaObservation
		switch target.Scope.IdentityID {
		case f.bypass:
			require.Equal(t, "fixture:quota-native:bypass", target.RemoteRef)
			v = quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "old")
		case replacement:
			require.NotEmpty(t, target.RemoteRef)
			v = quotaEvidence(f, 2, 1, 0, 0, 0, "replacement")
			v.QuotaCounterScope.IdentityID = replacement
		default:
			return v, ErrQuotaRead
		}
		v.NativeStatus = "DISABLED"
		return v, nil
	}})
	v, err := store.ResolveReissueCounter(owner, f.owner, command.ID, "fixture_counter_attempt")
	require.NoError(t, err)
	require.Equal(t, 2, reads)
	require.NoError(t, store.RebindCounter(owner, f.owner, command.ID, v))
	require.NoError(t, store.RebindCounter(owner, f.owner, command.ID, v), "same settled binding replay is idempotent")
	_, err = store.ResolveReissueCounter(owner, f.owner, command.ID, "fixture_counter_attempt")
	require.ErrorIs(t, err, errCredentialCounterBound)
	require.Equal(t, 2, reads, "already rebound counters need no further provider lookup")
	f.s.SetCounterAuthority(quotaFixtureAuthority{})
	f.bypass = replacement
	drainQuotaFixture(t, &f)
	tx, err := f.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	counter, err := readCounter(ctx, tx, f.owner)
	require.NoError(t, err)
	require.NoError(t, tx.Rollback())
	_, err = f.s.OpenGeneration(ctx, quotaEvidence(f, counter.IdentityEpoch, counter.Generation, counter.RawHighwater, counter.PeriodHighwater, 0, "replace_new_baseline"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	after, err := f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	require.Equal(t, before.Devices, after.Devices)
	require.Equal(t, before.Expiry, after.Expiry)
	var remaining int64
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes-billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&remaining))
	require.EqualValues(t, 7_000_000_000, remaining)
	var oldEnabled int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM remote_identities r JOIN vpn_projection p ON p.identity_id=r.id WHERE r.state='retired' AND p.desired->'native'->>'enabled'='true'`).Scan(&oldEnabled))
	require.Zero(t, oldEnabled)
	status, err := store.Case(owner, f.owner, command.ID)
	require.NoError(t, err)
	require.Equal(t, "applied", status.State)
	require.False(t, status.NativePending)
	require.False(t, status.CounterPending)
}
