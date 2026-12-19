package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
)

func TestActivationSQLActualOwnerRouteExportAndCurrentAuthority(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	db := testutil.Postgres(t)
	repo := repository.New(db)
	var staff int
	require.NoError(t, db.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES('fixture-operations','fixture-hash','admin','fixture') RETURNING id`).Scan(&staff))
	ctx := context.Background()
	now := func() time.Time { return *f.Now }
	a, err := v1candidate.NewPeriodAllocator(ctx, f.DB, now, nil, nil)
	require.NoError(t, err)
	drafts, err := v1candidate.NewDraftStore(ctx, f.DB, v1candidate.DraftPolicy{TTL: 30 * time.Second, DataPolicyRef: "synthetic-only", Limits: orderdraft.Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 20, PSPMaximumMinor: 100000, DeviceEvidenceRef: "synthetic", PSPEvidenceRef: "synthetic"}}, now)
	require.NoError(t, err)
	reads, err := v1candidate.NewOrderReads(a, drafts)
	require.NoError(t, err)
	guard := &operationRouteAuthority{}
	sales, err := v1candidate.NewSalesStore(f.DB, now, guard)
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,false,1)`, uuid.NewString())
	require.NoError(t, err)
	ops, err := v1candidate.NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	cfg := &config.Config{JWTAdminSecret: "synthetic-owner-operation-route-secret"}
	h, err := admin.NewHandler(cfg, repo, nil, nil, nil, nil).WithR1Operations(ops)
	require.NoError(t, err)
	mux := http.NewServeMux()
	registerAdminRoutes(mux, h, cfg, repo.AdminUser)
	token, err := auth.GenerateJWT(cfg.JWTAdminSecret, staff, "fixture-operations", "admin")
	require.NoError(t, err)
	send := func(method, path string, body any, signed bool) *httptest.ResponseRecorder {
		var raw []byte
		if body != nil {
			raw, err = json.Marshal(body)
			require.NoError(t, err)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if signed {
			req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	path := "/api/admin/operations?" + url.Values{"view": {"activation"}, "from": {f.Now.Add(-time.Hour).UTC().Format(time.RFC3339Nano)}, "to": {f.Now.Add(time.Hour).UTC().Format(time.RFC3339Nano)}}.Encode()
	require.Equal(t, 401, send("GET", path, nil, false).Code)
	w := send("GET", path, nil, true)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	var view v1candidate.ActivationSummary
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	require.Equal(t, "UTC", view.Timezone)
	require.Equal(t, "1", view.PaidOrders)
	require.Nil(t, view.WorkingTunnelAccounts)
	require.Equal(t, "UNAVAILABLE", view.SourceAttribution)
	for _, private := range []string{f.Owner, f.Order, "payment_url", "password", "telegram_id"} {
		require.NotContains(t, w.Body.String(), private)
	}
	again := send("GET", path, nil, true)
	require.Equal(t, 200, again.Code, again.Body.String())
	require.JSONEq(t, w.Body.String(), again.Body.String())
	require.Equal(t, 400, send("GET", path+"&user_id="+f.Owner, nil, true).Code)
	guard.revoked = true
	require.Equal(t, 403, send("GET", path, nil, true).Code)
	guard.revoked = false
	_, err = db.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, staff)
	require.NoError(t, err)
	require.Equal(t, 403, send("GET", path, nil, true).Code)
}
