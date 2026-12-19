package http

import (
	"bytes"
	"context"
	"database/sql"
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
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
)

// Synthetic current-session authority, not a production binding or permission.
type operationRouteAuthority struct{ revoked bool }

func (a *operationRouteAuthority) AuthorizeSales(_ context.Context, _ *sql.Tx, p actor.Principal, _ time.Time) error {
	_, _, _, present := p.StaffSessionProof()
	if a.revoked || !present {
		return actor.ErrForbidden
	}
	return p.Authorize(actor.Owner, "")
}
func (*operationRouteAuthority) VerifySalesResume(context.Context, *sql.Tx, string, time.Time) error {
	return nil
}
func TestOwnerOperationsSQLActualOwnerRouteReadRetryAndRoleRevocation(t *testing.T) {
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
	require.Equal(t, 401, send("GET", "/api/admin/operations", nil, false).Code)
	w := send("GET", "/api/admin/operations?user_id="+f.Owner, nil, true)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "squad_uuids")
	financeURL := "/api/admin/operations?" + url.Values{"view": {"finance"}, "from": {f.Now.Add(-time.Hour).UTC().Format(time.RFC3339Nano)}, "to": {f.Now.Add(time.Hour).UTC().Format(time.RFC3339Nano)}}.Encode()
	require.Equal(t, 401, send("GET", financeURL, nil, false).Code)
	w = send("GET", financeURL, nil, true)
	require.Equal(t, 200, w.Code, w.Body.String())
	var finance v1candidate.FinancialSummary
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &finance))
	require.Equal(t, "RUB", finance.Currency)
	require.Equal(t, "UTC", finance.Timezone)
	require.Equal(t, "0", finance.GrossCollectedMinor, "fixture provider is synthetic and must not be counted as real gross")
	require.Equal(t, "real", finance.DataScope)
	require.Nil(t, finance.FeesMinor)
	require.Equal(t, "UNRECONCILED", finance.StatementReconciliation)
	command := v1candidate.OwnerOperationCommand{ID: uuid.NewString(), Action: "retry_paid", Reason: "owner_retry", OwnerID: f.Owner, OrderID: f.Order}
	w = send("POST", "/api/admin/operations", command, true)
	require.Equal(t, 200, w.Code, w.Body.String())
	w = send("POST", "/api/admin/operations", command, true)
	require.Equal(t, 200, w.Code, w.Body.String())
	var count int
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE user_id=$1`, f.Owner).Scan(&count))
	require.Equal(t, 1, count)
	require.Equal(t, 400, send("POST", "/api/admin/operations", map[string]any{"confirmed": true}, true).Code)
	guard.revoked = true
	require.Equal(t, 403, send("GET", financeURL, nil, true).Code)
	require.Equal(t, 403, send("POST", "/api/admin/operations", command, true).Code)
	guard.revoked = false
	_, err = db.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, staff)
	require.NoError(t, err)
	require.Equal(t, 403, send("GET", "/api/admin/operations", nil, true).Code)
	require.Equal(t, 403, send("GET", financeURL, nil, true).Code)
	require.Equal(t, 403, send("POST", "/api/admin/operations", command, true).Code)
}
