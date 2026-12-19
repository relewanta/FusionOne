package r1profile

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
)

func TestClosedTestReadOnlyConfigDoesNotAcceptTermsOrAuthorizePurchase(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	config := f.request("GET", "/api/web/config", "")
	require.Equal(t, 200, config.Code)
	var before map[string]any
	require.NoError(t, json.Unmarshal(config.Body.Bytes(), &before))
	require.Equal(t, false, before["closed_test_readonly"])
	f.auth.ClosedTest, _ = parseClosedTestPolicy(initPolicy)
	f.cfg.Auth = &f.auth
	f.cfg.Business = businessFixturePolicy()
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started
	config = f.request("GET", "/api/web/config", "")
	require.Equal(t, 200, config.Code)
	var after map[string]any
	require.NoError(t, json.Unmarshal(config.Body.Bytes(), &after))
	require.Equal(t, true, after["closed_test_readonly"])
	require.Equal(t, false, after["documents_ready"])
	require.NotEqual(t, before["public_revision"], after["public_revision"])
	for _, key := range []string{"allowed_telegram_ids", "owner_approval_ref", "legal_version"} {
		require.NotContains(t, after, key)
	}
	offer := seedCanonicalMonthly(t, f, f.now)
	cookie, _ := f.mini(t, 987654321)
	profile := f.request("GET", "/api/user/me", "", cookie)
	require.Equal(t, 200, profile.Code)
	require.Contains(t, profile.Body.String(), `"agreements_accepted":false`)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=987654321`).Scan(&owner))
	selection, err := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 3, Currency: "RUB", Revision: 1})
	require.NoError(t, err)
	facts := func() []int {
		values := make([]int, 4)
		require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM orders),(SELECT count(*) FROM legal_acceptances),(SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events)`).Scan(&values[0], &values[1], &values[2], &values[3]))
		return values
	}
	priorFacts := facts() // Existing fixture includes a DIFFERENT owner's paid order.
	quote := f.request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 503, quote.Code, quote.Body.String())
	require.Contains(t, quote.Body.String(), `"code":"order_read_unavailable"`)
	require.Equal(t, priorFacts, facts(), "preview must preserve preexisting paid facts")
	var ownedFacts int
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM orders WHERE user_id=$1)+(SELECT count(*) FROM access_periods WHERE user_id=$1)+(SELECT count(*) FROM legal_acceptances WHERE user_id=$1)+(SELECT count(*) FROM financial_events WHERE user_id=$1)`, owner).Scan(&ownedFacts))
	require.Zero(t, ownedFacts)
	// Synthetic publication exists only in this isolated SQL fixture. Once
	// documents exist, even closed TEST returns to the ordinary consent screen.
	archive, err := v1candidate.NewLegalArchive(t.Context(), f.startup.db, f.auth.Now, canonicalLegalFixtureAuthority{})
	require.NoError(t, err)
	ownerCtx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "fixture-owner", Role: "admin"})
	_, err = archive.Publish(ownerCtx, v1candidate.LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_publication"}, v1candidate.LegalBundle{Seller: v1candidate.LegalSeller{Name: "SYNTHETIC SELLER", Form: "self_employed", Contact: "fixture@example.test", SettlementProcess: "SYNTHETIC", ManualRefundProcess: "SYNTHETIC", ApprovalRef: "fixture_legal_approval"}, Terms: "SYNTHETIC terms", Rules: "SYNTHETIC rules", Privacy: "SYNTHETIC privacy"})
	require.NoError(t, err)
	config = f.request("GET", "/api/web/config", "")
	require.Equal(t, 200, config.Code)
	require.NoError(t, json.Unmarshal(config.Body.Bytes(), &after))
	require.Equal(t, false, after["closed_test_readonly"])
	require.Equal(t, true, after["documents_ready"])
	quote = f.request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 403, quote.Code, quote.Body.String())
	require.Contains(t, quote.Body.String(), `"code":"agreements_required"`)
	require.Equal(t, priorFacts, facts())
}
