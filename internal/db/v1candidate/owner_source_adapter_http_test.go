package v1candidate_test

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/http/admin"
	"strings"
	"testing"
	"time"
)

func TestOwnerSourceAdapterSQLHTTPGrantPreviewApplyAndDevices(t *testing.T) {
	db, store, c, policy, ctx, now := v1candidate.OwnerSourceAdapterFixture(t)
	port, err := admin.NewOwnerSourcesHTTP(store, func(context.Context, string) (catalog.ServerPolicy, error) { return policy, nil }, func() time.Time { return *now }, time.Minute, 8)
	require.NoError(t, err)
	h, err := (&admin.Handler{}).WithR1OwnerSources(port)
	require.NoError(t, err)
	call := func(body map[string]any, devices bool) *httptest.ResponseRecorder {
		raw, e := json.Marshal(body)
		require.NoError(t, e)
		r := httptest.NewRequest("POST", "/api/admin/add_days", strings.NewReader(string(raw))).WithContext(ctx)
		w := httptest.NewRecorder()
		if devices {
			h.HandleWebAdminSetDevices(w, r)
		} else {
			h.HandleWebAdminAddDays(w, r)
		}
		return w
	}
	body := map[string]any{"command_id": c.ID, "user_id": c.OwnerID, "days": 3, "reason": c.Reason, "account_revision": 1}
	w := call(body, false)
	require.Equal(t, 200, w.Code, w.Body.String())
	var grant struct {
		PeriodID string `json:"period_id"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &grant))
	w = call(body, false)
	require.Equal(t, 200, w.Code, w.Body.String())
	body = map[string]any{"command_id": "10000000-0000-0000-0000-000000017000", "user_id": c.OwnerID, "period_id": grant.PeriodID, "days": -1, "reason": "owner_correction", "account_revision": 1}
	w = call(body, false)
	require.Equal(t, 409, w.Code)
	body["preview_only"] = true
	w = call(body, false)
	require.Equal(t, 200, w.Code, w.Body.String())
	var preview struct {
		PreviewID string `json:"preview_id"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &preview))
	require.NotEmpty(t, preview.PreviewID)
	delete(body, "preview_only")
	body["preview_id"] = preview.PreviewID
	for range 2 {
		w = call(body, false)
		require.Equal(t, 200, w.Code, w.Body.String())
	}
	var count, adjustments int
	var start, end time.Time
	require.NoError(t, db.QueryRow(`SELECT starts_at,ends_at FROM access_periods WHERE id=$1`, grant.PeriodID).Scan(&start, &end))
	require.Equal(t, 48*time.Hour, end.Sub(start))
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM entitlement_adjustments)`).Scan(&count, &adjustments))
	require.Equal(t, 3, count)
	require.Equal(t, 1, adjustments)
	body = map[string]any{"command_id": "10000000-0000-0000-0000-000000017001", "user_id": c.OwnerID, "devices": 11, "reason": "allocation_check", "account_revision": 1}
	require.Equal(t, 409, call(body, true).Code)
	body["devices"] = 10
	require.Equal(t, 200, call(body, true).Code)
}
