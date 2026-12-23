package r1profile

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/orderdraft"
)

func TestCanonicalAdminTariffCRUDUsesCanonicalRowsAndPublicationFence(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.cfg.Business = businessFixturePolicy()
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started
	seededOffer := seedCanonicalMonthly(t, f, f.now)
	var initialSquad string
	require.NoError(t, f.f.DB.QueryRow(`SELECT ordinary_policy->'squad_uuids'->>0 FROM product_policy WHERE singleton`).Scan(&initialSquad))
	_, err = f.f.DB.Exec(`DELETE FROM tariffs WHERE id=$1`, seededOffer)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`DELETE FROM product_policy`)
	require.NoError(t, err)
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-tariff-owner"), bcrypt.MinCost)
	require.NoError(t, err)
	var ownerID int
	err = f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES('tariff-owner',$1,'admin','Owner') RETURNING id`, string(hash)).Scan(&ownerID)
	require.NoError(t, err)
	const secret = "JBSWY3DPEHPK3PXP"
	encrypted, err := f.auth.Config.MFAKeys.Encrypt(strconv.Itoa(ownerID), secret)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,true,0)`, ownerID, encrypted)
	require.NoError(t, err)
	code, err := auth.TOTP(secret, f.now.Unix()/30)
	require.NoError(t, err)
	login := f.request("POST", "/api/admin/login", `{"login":"tariff-owner","password":"fixture-tariff-owner","code":"`+code+`"}`)
	require.Equal(t, http.StatusOK, login.Code, login.Body.String())
	cookie := login.Result().Cookies()[0]

	list := f.request("GET", "/api/admin/tariffs", "", cookie)
	require.Equal(t, 200, list.Code, list.Body.String())
	var tariffs []canonicalAdminTariffDTO
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &tariffs))
	require.Empty(t, tariffs)

	body := `{"name":"90 дней","description":"Ручной черновик","price":599.99,"duration_days":90,"included_devices":4,"extra_device_price":150,"is_active":false,"sort_order":90,"squad_uuids":["` + initialSquad + `"]}`
	created := f.request("POST", "/api/admin/tariffs", body, cookie)
	require.Equal(t, 201, created.Code, created.Body.String())
	var draft canonicalAdminTariffDTO
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &draft))
	require.Equal(t, "draft", draft.SaleState)
	require.Equal(t, "1", draft.Revision)
	require.Equal(t, []string{initialSquad}, draft.SquadUUIDs)
	require.EqualValues(t, 4, draft.IncludedDevices)
	require.EqualValues(t, 90, draft.SortOrder)
	list = f.request("GET", "/api/admin/tariffs", "", cookie)
	require.Equal(t, 200, list.Code, list.Body.String())
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &tariffs))
	require.Len(t, tariffs, 1)
	require.Equal(t, draft.ID, tariffs[0].ID)
	require.Equal(t, "90 дней", tariffs[0].Name)
	var cents int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT base_price_minor FROM tariffs WHERE id=$1`, draft.ID).Scan(&cents))
	require.EqualValues(t, 59999, cents)

	updatedBody := `{"name":"90 дней","description":"Изменено","price":600,"duration_days":90,"included_devices":5,"extra_device_price":150,"is_active":false,"sort_order":80,"squad_uuids":["` + tariffs[0].SquadUUIDs[0] + `"],"expected_revision":"1"}`
	updated := f.request("PUT", "/api/admin/tariffs/"+draft.ID, updatedBody, cookie)
	require.Equal(t, 200, updated.Code, updated.Body.String())
	require.NoError(t, json.Unmarshal(updated.Body.Bytes(), &draft))
	require.Equal(t, "2", draft.Revision)
	require.EqualValues(t, 5, draft.IncludedDevices)
	require.EqualValues(t, 80, draft.SortOrder)
	list = f.request("GET", "/api/admin/tariffs", "", cookie)
	require.Equal(t, 200, list.Code, list.Body.String())
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &tariffs))
	require.Len(t, tariffs, 1)
	require.Equal(t, "Изменено", tariffs[0].Description)
	require.EqualValues(t, 600, tariffs[0].Price)
	require.EqualValues(t, 80, tariffs[0].SortOrder)
	var savedOrder int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT sort_order FROM tariff_editor_fields WHERE tariff_id=$1`, draft.ID).Scan(&savedOrder))
	require.EqualValues(t, 80, savedOrder)

	request := httptest.NewRequest(http.MethodDelete, "/api/admin/tariffs/"+draft.ID, nil)
	request.Host = "my.example.test"
	request.RemoteAddr = "fixture-203.0.113.8:1234"
	request.AddCookie(cookie)
	request.Header.Set("If-Match", "2")
	response := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(response, request)
	require.Equal(t, 200, response.Code, response.Body.String())
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM tariffs WHERE id=$1`, draft.ID).Scan(&count))
	require.Zero(t, count)

	active := f.request("POST", "/api/admin/tariffs", strings.Replace(body, `"is_active":false`, `"is_active":true`, 1), cookie)
	require.Equal(t, 409, active.Code, active.Body.String())
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM tariffs`).Scan(&count))
	require.Zero(t, count, "failed publication request must not create an available offer")
	var policyCount int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM product_policy WHERE singleton AND ordinary_policy->'squad_uuids'->>0=$1`, initialSquad).Scan(&policyCount))
	require.Equal(t, 1, policyCount, "first draft must atomically persist its shared Squad policy")
}

func TestCanonicalPublishedTariffEditKeepsSalesAndFreezesExistingOrderTerms(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	policy := businessFixturePolicy()
	minimum, trial := int64(100), int64(3)
	policy.Publication = &PublicationConfig{MinimumMinor: &minimum, TrialDevices: &trial}
	f.cfg.Business = policy
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started
	offerID := seedCanonicalMonthly(t, f, f.now)
	_, err = f.f.DB.Exec(`UPDATE tariffs SET extra_seat_rate=jsonb_set(extra_seat_rate,'{psp_minimum_minor}','100') WHERE id=$1`, offerID)
	require.NoError(t, err)
	password := "fixture-published-tariff-owner"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	var ownerID int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES('published-tariff-owner',$1,'admin','Owner') RETURNING id`, string(hash)).Scan(&ownerID))
	const secret = "JBSWY3DPEHPK3PXP"
	encrypted, err := f.auth.Config.MFAKeys.Encrypt(strconv.Itoa(ownerID), secret)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,true,0)`, ownerID, encrypted)
	require.NoError(t, err)
	code, err := auth.TOTP(secret, f.now.Unix()/30)
	require.NoError(t, err)
	login := f.request("POST", "/api/admin/login", `{"login":"published-tariff-owner","password":"`+password+`","code":"`+code+`"}`)
	require.Equal(t, 200, login.Code, login.Body.String())
	cookie := login.Result().Cookies()[0]

	publication, err := json.Marshal(map[string]any{"offer": v1candidate.CatalogPublicationCommand{ID: uuid.NewString(), OfferID: offerID, Reason: "fixture_initial_publication", ExpectedRevision: 1}})
	require.NoError(t, err)
	require.Equal(t, 204, f.request("POST", "/api/admin/catalog/publication", string(publication), cookie).Code)
	reader, err := v1candidate.NewCatalogReader(t.Context(), f.startup.db)
	require.NoError(t, err)
	oldTerms, err := reader.Select(t.Context(), offerID)
	require.NoError(t, err)
	oldLimits := policy.Limits
	oldQuote, err := orderdraft.Ordinary(oldTerms, 4, oldLimits)
	require.NoError(t, err)
	userID, orderID := uuid.NewString(), uuid.NewString()
	createdAt := f.now.UTC().Truncate(time.Microsecond)
	_, err = f.f.DB.Exec(`INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, userID)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,created_at) VALUES($1,$2,'ordinary_period',1,$3,$4,$5,'RUB',$6,1,'web','draft',$7)`, orderID, userID, string(oldQuote.Bytes()), oldQuote.Hash(), oldQuote.Snapshot().AmountMinor, createdAt.Add(time.Minute), createdAt)
	require.NoError(t, err)

	var squads struct {
		UUIDs []string `json:"squad_uuids"`
	}
	var raw []byte
	require.NoError(t, f.f.DB.QueryRow(`SELECT ordinary_policy FROM product_policy WHERE singleton`).Scan(&raw))
	require.NoError(t, json.Unmarshal(raw, &squads))
	edit := func(revision string, price float64, devices int64) string {
		body, e := json.Marshal(canonicalAdminTariffDTO{Name: "Месяц плюс", Description: "Новые условия", Price: price, DurationDays: 45, IncludedDevices: devices, ExtraDevicePrice: 75, IsActive: true, SortOrder: 30, SquadUUIDs: squads.UUIDs, ExpectedRevision: revision})
		require.NoError(t, e)
		return string(body)
	}

	// An inbound order holds the shared fence through its snapshot transaction.
	// The published edit must wait, then commit one complete new revision.
	lockTx, err := f.f.DB.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	_, err = lockTx.ExecContext(context.Background(), `SELECT pg_advisory_xact_lock_shared(hashtextextended('fusion:inbound-policy',0))`)
	require.NoError(t, err)
	editBody := edit("2", 250, 5)
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- f.request("PUT", "/api/admin/tariffs/"+offerID, editBody, cookie) }()
	select {
	case response := <-result:
		t.Fatalf("live tariff edit bypassed the sales admission fence: %d %s", response.Code, response.Body.String())
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, lockTx.Commit())
	updated := <-result
	require.Equal(t, 200, updated.Code, updated.Body.String())
	var saved canonicalAdminTariffDTO
	require.NoError(t, json.Unmarshal(updated.Body.Bytes(), &saved))
	require.True(t, saved.IsActive)
	require.Equal(t, "3", saved.Revision)
	require.EqualValues(t, 5, saved.IncludedDevices)

	newTerms, err := reader.Select(t.Context(), offerID)
	require.NoError(t, err)
	require.EqualValues(t, 25000, newTerms.Snapshot().BaseMinor)
	require.EqualValues(t, 5, newTerms.IncludedDevices())
	require.EqualValues(t, 45, newTerms.Snapshot().DurationDays)
	newQuote, err := orderdraft.Ordinary(newTerms, 5, policy.Limits)
	require.NoError(t, err)
	require.EqualValues(t, 25000, newQuote.Snapshot().AmountMinor)
	var frozenRaw []byte
	var frozenHash string
	require.NoError(t, f.f.DB.QueryRow(`SELECT snapshot,snapshot_hash FROM orders WHERE id=$1 AND user_id=$2`, orderID, userID).Scan(&frozenRaw, &frozenHash))
	oldOrder, err := orderdraft.Restore(frozenRaw, frozenHash)
	require.NoError(t, err)
	require.Equal(t, oldQuote.Hash(), oldOrder.Hash())
	require.EqualValues(t, 19900, oldOrder.Snapshot().Terms.BaseMinor)
	require.EqualValues(t, 3, oldOrder.Snapshot().Terms.IncludedDevices)

	// An intrinsically valid tariff edit is saved even below the configured
	// Platega minimum; purchase admission remains responsible for that limit.
	updatedBelowMerchantMinimum := f.request("PUT", "/api/admin/tariffs/"+offerID, edit("3", 0.5, 5), cookie)
	require.Equal(t, 200, updatedBelowMerchantMinimum.Code, updatedBelowMerchantMinimum.Body.String())
	var price, revision int64
	var state string
	require.NoError(t, f.f.DB.QueryRow(`SELECT base_price_minor,revision,sale_state FROM tariffs WHERE id=$1`, offerID).Scan(&price, &revision, &state))
	require.EqualValues(t, 50, price)
	require.EqualValues(t, 4, revision)
	require.Equal(t, "available", state)
	lowTerms, err := reader.Select(t.Context(), offerID)
	require.NoError(t, err)
	_, err = orderdraft.Ordinary(lowTerms, 5, policy.Limits)
	require.Error(t, err, "purchase admission still applies the provider minimum")
}
