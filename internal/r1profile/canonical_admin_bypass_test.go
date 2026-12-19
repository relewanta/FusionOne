package r1profile

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCanonicalAdminBypassConfigAndPackageDraftArePersistent(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	seedCanonicalMonthly(t, f, f.now)
	f.cfg.Business = businessFixturePolicy()
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started
	cookie, _ := supportStaffSecurityFixture(t, f, "admin")

	squad := uuid.NewString()
	configBody, err := json.Marshal(map[string]any{"enabled": true, "squad_ids": []string{squad}, "expected_revision": "1"})
	require.NoError(t, err)
	saved := f.request("POST", "/api/admin/bypass", string(configBody), cookie)
	require.Equal(t, 200, saved.Code, saved.Body.String())
	var config struct {
		Config struct {
			Revision string `json:"revision"`
			Enabled  bool   `json:"enabled"`
		} `json:"config"`
	}
	require.NoError(t, json.Unmarshal(saved.Body.Bytes(), &config))
	require.True(t, config.Config.Enabled)
	require.Equal(t, "2", config.Config.Revision)

	packageID := uuid.NewString()
	draftBody, err := json.Marshal(map[string]any{"name": "Тестовый пакет", "traffic_bytes": int64(10_000_000_000), "price": 50, "is_active": false, "expected_revision": "new"})
	require.NoError(t, err)
	draft := f.request("PUT", "/api/admin/bypass/packages/"+packageID, string(draftBody), cookie)
	require.Equal(t, 200, draft.Code, draft.Body.String())
	list := f.request("GET", "/api/admin/bypass", "", cookie)
	require.Equal(t, 200, list.Code, list.Body.String())
	require.Contains(t, list.Body.String(), `"name":"Тестовый пакет"`)
	require.Contains(t, list.Body.String(), `"is_active":false`)
	var state, name string
	require.NoError(t, f.f.DB.QueryRow(`SELECT p.sale_state,e.name FROM bypass_packages p JOIN bypass_package_editor_fields e ON e.package_id=p.id WHERE p.id=$1`, packageID).Scan(&state, &name))
	require.Equal(t, "draft", state)
	require.Equal(t, "Тестовый пакет", name)
}
