package r1profile

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/db/v1candidate"
)

func TestCanonicalPublicationSQLBeforeExposureRBACAndReplay(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	var closedScopes int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode <> 'open'`).Scan(&closedScopes))
	require.Equal(t, 4, closedScopes, "publication must remain independent of closed global sales")
	offer := seedCanonicalMonthly(t, f, f.now)
	policy := businessFixturePolicy()
	minimum, trial := int64(1), int64(3)
	policy.Publication = &PublicationConfig{MinimumMinor: &minimum}
	allocator, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, f.auth.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, allocator, f.auth)
	require.NoError(t, err)
	policy.Checkout = localCheckoutFixture("http://127.0.0.1:1")
	require.ErrorIs(t, ingress.bindBusiness(t.Context(), policy), ErrStartup, "cannot publish below the configured merchant minimum")
	policy.Checkout = nil
	require.NoError(t, ingress.bindBusiness(t.Context(), policy))
	f.startup.ingress = ingress.Handler()
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-publication"), bcrypt.MinCost)
	require.NoError(t, err)
	var publisherID int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('publisher',$1,'admin') RETURNING id`, string(hash)).Scan(&publisherID))
	owner := supportExistingStaffSecurityFixture(t, f, publisherID, "publisher", "fixture-publication")
	command := v1candidate.CatalogPublicationCommand{ID: uuid.NewString(), OfferID: offer, Reason: "fixture_publication", ExpectedRevision: 1}
	body, _ := json.Marshal(map[string]any{"offer": command})
	path := "/api/admin/catalog/publication"
	require.Equal(t, 401, f.request("POST", path, string(body)).Code)
	_, err = f.f.DB.Exec(`UPDATE tariffs SET sale_state='paused',extra_seat_rate=jsonb_set(extra_seat_rate,'{rate_minor}','0') WHERE id=$1`, offer)
	require.NoError(t, err)
	require.Equal(t, 409, f.request("POST", path, string(body), owner).Code)
	var state string
	require.NoError(t, f.f.DB.QueryRow(`SELECT sale_state FROM tariffs WHERE id=$1`, offer).Scan(&state))
	require.Equal(t, "paused", state)
	_, err = f.f.DB.Exec(`UPDATE tariffs SET extra_seat_rate=jsonb_set(extra_seat_rate,'{rate_minor}','103') WHERE id=$1`, offer)
	require.NoError(t, err)
	for range 2 {
		require.Equal(t, 204, f.request("POST", path, string(body), owner).Code)
	}
	var openScopes int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode = 'open'`).Scan(&openScopes))
	require.Zero(t, openScopes, "publishing a tariff must not open global sales")
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM admin_audit WHERE id=$1`, command.ID).Scan(&count))
	require.Equal(t, 1, count)
	_, err = f.f.DB.Exec(`UPDATE tariffs SET base_price_minor=1 WHERE id=$1`, offer)
	require.NoError(t, err)
	discount := v1candidate.DiscountPublicationCommand{ID: uuid.NewString(), Code: "IMPOSSIBLE99", Percent: 99, MaxUses: 1, TariffIDs: []string{offer}, Reason: "fixture_discount"}
	discountBody, _ := json.Marshal(map[string]any{"discount": discount})
	require.Equal(t, 409, f.request("POST", path, string(discountBody), owner).Code)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM promo_definitions WHERE code='IMPOSSIBLE99'`).Scan(&count))
	require.Zero(t, count)
	require.Equal(t, 400, f.request("POST", path, `{"offer":{},"discount":{}}`, owner).Code)
	trial = 11 // launch cap is ten, never silently clamp trial policy.
	policy.Publication.TrialDevices = &trial
	command.ID = uuid.NewString()
	body, _ = json.Marshal(map[string]any{"offer": command})
	require.Equal(t, 409, f.request("POST", path, string(body), owner).Code)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE login='publisher'`)
	require.NoError(t, err)
	require.Equal(t, 403, f.request("POST", path, string(body), owner).Code)
}
