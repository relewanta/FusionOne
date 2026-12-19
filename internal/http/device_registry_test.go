package http

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
	"strings"
	"testing"
	"time"
)

type routeRegistryAuthority struct{}

func (routeRegistryAuthority) VerifyDeviceEnforcement(context.Context, v1candidate.DeviceEnforcementScope) error {
	return nil
}
func (routeRegistryAuthority) VerifyDeviceRequest(context.Context, v1candidate.DeviceEnforcementScope, v1candidate.DeviceAdmissionRequest) error {
	return nil
}
func (routeRegistryAuthority) VerifyDeviceOwner(ctx context.Context, owner string, _ int64) error {
	return actor.FromContext(ctx).Authorize(actor.Self, owner)
}
func TestDeviceRegistrySQLRealRouterSharedListAddonDecreaseAndOwner(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	legacy := testutil.Postgres(t)
	repo := repository.New(legacy)
	ctx := context.Background()
	cfg := &config.Config{JWTUserSecret: "synthetic-registry-route-secret"}
	for _, id := range []string{f.Owner, f.OtherOwner} {
		_, err := legacy.Exec(`INSERT INTO users(id) VALUES($1)`, id)
		require.NoError(t, err)
	}
	require.NoError(t, repo.Settings.SetMultiple(ctx, map[string]string{"terms_url": "https://example.test/terms", "privacy_url": "https://example.test/privacy", "legal_revision": "fixture"}))
	settings, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	for _, id := range []string{f.Owner, f.OtherOwner} {
		require.NoError(t, repo.RecordLegalAcceptance(ctx, uuid.MustParse(id), settings.LegalVersion(), "web", map[string]string{}, 0, 0, 0))
	}
	*f.Now = f.Now.Add(12 * time.Hour)
	allocator, err := v1candidate.NewPeriodAllocator(ctx, f.DB, func() time.Time { return *f.Now }, nil, nil)
	require.NoError(t, err)
	devices, err := v1candidate.NewDeviceAdmissionStore(allocator, routeRegistryAuthority{})
	require.NoError(t, err)
	draft, err := v1candidate.NewDraftStore(ctx, f.DB, v1candidate.DraftPolicy{TTL: 30 * time.Second, DataPolicyRef: "synthetic-only", Limits: orderdraft.Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 20, PSPMaximumMinor: 100000, DeviceEvidenceRef: "synthetic-not-native-proof", PSPEvidenceRef: "synthetic-not-merchant-proof"}}, func() time.Time { return *f.Now })
	require.NoError(t, err)
	var raw []byte
	var hash string
	require.NoError(t, f.DB.QueryRow(`SELECT policy_snapshot,policy_hash FROM access_periods WHERE id=$1`, f.Period).Scan(&raw, &hash))
	quote, err := orderdraft.Restore(raw, hash)
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO inbound_guard_state VALUES(TRUE,$1,$2,1);`, strings.Repeat("a", 64), *f.Now)
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO inbound_policy_checks VALUES($1,$2,'clear','fixture',$2,$3,$4,1)`, quote.Snapshot().Terms.PolicyHash, strings.Repeat("a", 64), *f.Now, f.Now.Add(time.Hour))
	require.NoError(t, err)
	reads, err := v1candidate.NewOrderReads(allocator, draft)
	require.NoError(t, err)
	quotes, err := v1candidate.NewPurchaseQuotes(reads)
	require.NoError(t, err)
	h := web.NewHandler(cfg, repo, nil, nil, nil, nil, nil, nil, nil)
	require.NoError(t, h.SetR1Devices(allocator, devices))
	h.SetR1PurchaseQuotes(quotes)
	mux := http.NewServeMux()
	registerWebRoutes(mux, h, cfg)
	send := func(method, path, owner string, payload any) *httptest.ResponseRecorder {
		var body []byte
		if payload != nil {
			body, err = json.Marshal(payload)
			require.NoError(t, err)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		if owner != "" {
			token, e := auth.GenerateUserJWT(cfg.JWTUserSecret, uuid.MustParse(owner), "")
			require.NoError(t, e)
			req.AddCookie(&http.Cookie{Name: "user_token", Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, 401, send("POST", "/api/user/devices/"+f.Devices[0]+"/unbind", "", nil).Code)
	for _, path := range []string{"/api/user/pay", "/api/user/devices/buy", "/api/user/bypass/pay"} {
		require.Equal(t, 409, send("POST", path, f.Owner, nil).Code, "legacy writers closed for R1 profile")
	}
	require.Equal(t, 409, send("DELETE", "/api/user/devices/old-raw-hwid", f.Owner, nil).Code)
	var first map[string]any
	for _, mode := range []string{"ordinary", "bypass"} {
		w := send("GET", "/api/user/devices?mode="+mode, f.Owner, nil)
		require.Equal(t, 200, w.Code, w.Body.String())
		var data map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &data))
		require.EqualValues(t, 4, data["used"])
		require.EqualValues(t, 10, data["limit"])
		if first != nil {
			require.Equal(t, first, data)
		}
		first = data
		require.NotContains(t, w.Body.String(), "hwid_hash")
		require.NotContains(t, w.Body.String(), "squad_uuids")
	}
	own := send("GET", "/api/user/devices", f.OtherOwner, nil)
	require.Equal(t, 200, own.Code)
	var other map[string]any
	require.NoError(t, json.Unmarshal(own.Body.Bytes(), &other))
	require.EqualValues(t, 0, other["used"])
	bad := map[string]any{"command_id": uuid.NewString(), "expected_revision": 1}
	require.Equal(t, 409, send("POST", "/api/user/devices/"+f.Devices[0]+"/unbind", f.OtherOwner, bad).Code)
	var revision int64
	require.NoError(t, f.DB.QueryRow(`SELECT revision FROM users WHERE id=$1`, f.Owner).Scan(&revision))
	q := send("POST", "/api/user/orders/quote", f.Owner, map[string]any{"schema_version": 1, "owner_ref": f.Owner, "currency": "RUB", "revision": revision, "kind": "device_extension", "product_ref": f.Period, "quantity": 1})
	require.Equal(t, 201, q.Code, q.Body.String())
	var extra map[string]any
	require.NoError(t, json.Unmarshal(q.Body.Bytes(), &extra))
	require.EqualValues(t, 52, extra["amount_minor"])
	good := map[string]any{"command_id": uuid.NewString(), "expected_revision": 1}
	path := "/api/user/devices/" + f.Devices[0] + "/unbind"
	require.Equal(t, 200, send("POST", path, f.Owner, good).Code)
	require.Equal(t, 200, send("POST", path, f.Owner, good).Code)
	v := send("GET", "/api/user/devices/cancel", f.Owner, nil)
	require.Equal(t, 200, v.Code, v.Body.String())
	var decrease v1candidate.DeviceDecreaseView
	require.NoError(t, json.Unmarshal(v.Body.Bytes(), &decrease))
	keep := []string{}
	for _, d := range decrease.Devices {
		keep = append(keep, d.ID)
	}
	command := v1candidate.DeviceDecreaseCommand{CommandID: uuid.NewString(), PeriodID: decrease.PeriodID, PeriodRevision: decrease.PeriodRevision, AnchorVersion: decrease.AnchorVersion, TargetLimit: 3, RegistryHash: decrease.RegistryHash, KeepDevices: keep}
	changed := send("POST", "/api/user/devices/cancel", f.Owner, command)
	require.Equal(t, 200, changed.Code, changed.Body.String())
	terms, err := allocator.ReadTerms(ctx, f.Owner)
	require.NoError(t, err)
	require.EqualValues(t, 10, terms.Devices, "decrease is not immediate")
}
