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
