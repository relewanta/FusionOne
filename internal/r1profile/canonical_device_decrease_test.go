package r1profile

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
)

func TestCanonicalDeviceDecreaseSQLConsentSelectionReplayAndPaidBoundary(t *testing.T) {
	f := newCanonicalAuthFixture(t, 10)
	a, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, f.auth.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, a, f.auth)
	require.NoError(t, err)
	require.NoError(t, ingress.bindBusiness(t.Context(), businessFixturePolicy()))
	f.startup.ingress = ingress.Handler()
	policy, err := ingress.reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	token, err := policy.IssueUser(f.auth.Config.JWTUserSecret, uuid.MustParse(f.f.Owner), "", f.now, time.Hour)
	require.NoError(t, err)
	cookie := &http.Cookie{Name: "user_token", Value: token}
	path := "/api/user/devices/cancel"
	require.Equal(t, 401, f.request("POST", path, `{}`).Code)
	w := f.request("GET", path, "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	var view v1candidate.DeviceDecreaseView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	require.GreaterOrEqual(t, len(view.Devices), 3)
	command := v1candidate.DeviceDecreaseCommand{CommandID: uuid.NewString(), PeriodID: view.PeriodID, PeriodRevision: view.PeriodRevision, AnchorVersion: view.AnchorVersion, RegistryHash: view.RegistryHash, TargetLimit: 3, KeepDevices: []string{view.Devices[0].ID, view.Devices[1].ID, view.Devices[2].ID}}
	body, _ := json.Marshal(command)
	require.Equal(t, 403, f.request("POST", path, string(body), cookie).Code)
	offer := seedCanonicalMonthly(t, f, f.now)
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	for range 2 {
		w = f.request("POST", path, string(body), cookie)
		require.Equal(t, 200, w.Code, w.Body.String())
		var plan v1candidate.DeviceDecreasePlan
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &plan))
		require.Equal(t, view.EffectiveAt, plan.AppliesAt)
		require.ElementsMatch(t, command.KeepDevices, plan.KeepDevices)
	}
	current, err := a.ReadTerms(t.Context(), f.f.Owner)
	require.NoError(t, err)
	require.EqualValues(t, 10, current.Devices)
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM device_change_plans WHERE user_id=$1`, f.f.Owner).Scan(&count))
	require.Equal(t, 1, count)
}
