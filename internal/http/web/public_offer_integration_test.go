package web

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
	"testing"
)

func TestPublicOfferSQLConfiguredAvailabilityNeverLeaksPrivateSquads(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	_, err := db.Exec(`DELETE FROM bypass_packages;INSERT INTO bypass_config(id,enabled,squad_ids) VALUES(true,false,'["60000000-0000-4000-8000-000000000001"]') ON CONFLICT(id) DO UPDATE SET enabled=false,squad_ids=EXCLUDED.squad_ids;INSERT INTO bypass_packages(id,name,traffic_bytes,price,is_active) VALUES('60000000-0000-4000-8000-000000000002','Configured package',1000000000,10.01,true)`)
	require.NoError(t, err)
	h := NewHandler(&config.Config{}, repo, nil, nil, nil, nil, nil, nil, nil)
	read := func() (bool, int) {
		w := httptest.NewRecorder()
		h.HandleWebConfig(w, httptest.NewRequest("GET", "/api/web/config", nil))
		require.Equal(t, 200, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), "60000000-0000-4000-8000-000000000001")
		var data struct {
			Enabled  bool                       `json:"bypass_enabled"`
			Packages []repository.BypassPackage `json:"bypass_packages"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &data))
		return data.Enabled, len(data.Packages)
	}
	enabled, n := read()
	require.False(t, enabled)
	require.Zero(t, n)
	_, err = db.Exec(`UPDATE bypass_config SET enabled=true`)
	require.NoError(t, err)
	enabled, n = read()
	require.True(t, enabled)
	require.Equal(t, 1, n)
	_, err = db.Exec(`UPDATE bypass_packages SET is_active=false`)
	require.NoError(t, err)
	enabled, n = read()
	require.False(t, enabled)
	require.Zero(t, n)
	_, err = db.Exec(`UPDATE bypass_config SET squad_ids='[]'`)
	require.NoError(t, err)
	enabled, n = read()
	require.False(t, enabled)
	require.Zero(t, n)
}

func TestPublicOfferOrderFollowsSavedAdminSortOrder(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	_, err := db.Exec(`INSERT INTO tariffs(id,name,description,price,duration_days,included_devices,extra_device_price,is_active,sort_order) VALUES
	 ('61000000-0000-4000-8000-000000000001','Short later','first value',199,30,3,50,true,20),
	 ('61000000-0000-4000-8000-000000000002','Long first','second value',999,365,3,50,true,10),
	 ('61000000-0000-4000-8000-000000000003','Long tie','third value',1499,730,3,50,true,10)`)
	require.NoError(t, err)
	h := NewHandler(&config.Config{}, repo, nil, nil, nil, nil, nil, nil, nil)
	w := httptest.NewRecorder()
	h.HandleWebConfig(w, httptest.NewRequest("GET", "/api/web/config", nil))
	require.Equal(t, 200, w.Code, w.Body.String())
	var response struct {
		Tariffs []repository.Tariff `json:"tariffs"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Len(t, response.Tariffs, 3)
	require.Equal(t, []string{
		"61000000-0000-4000-8000-000000000002",
		"61000000-0000-4000-8000-000000000003",
		"61000000-0000-4000-8000-000000000001",
	}, []string{response.Tariffs[0].ID.String(), response.Tariffs[1].ID.String(), response.Tariffs[2].ID.String()})
	require.Equal(t, []string{"Long first", "Long tie", "Short later"}, []string{response.Tariffs[0].Name, response.Tariffs[1].Name, response.Tariffs[2].Name})
	require.Equal(t, []int{10, 10, 20}, []int{response.Tariffs[0].SortOrder, response.Tariffs[1].SortOrder, response.Tariffs[2].SortOrder})
	require.Equal(t, []int{365, 730, 30}, []int{response.Tariffs[0].DurationDays, response.Tariffs[1].DurationDays, response.Tariffs[2].DurationDays})
	require.Equal(t, []float64{999, 1499, 199}, []float64{response.Tariffs[0].Price, response.Tariffs[1].Price, response.Tariffs[2].Price})
}
