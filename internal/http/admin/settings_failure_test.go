package admin

import (
	"errors"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

func TestSettingsFailureDoesNotReturnWritableDefaults(t *testing.T) {
	h, _, mock := setupOwnerCatalogTestEnv(t)
	mock.ExpectQuery("SELECT key, value FROM settings").WillReturnError(errors.New("database unavailable"))
	rec := httptest.NewRecorder()
	h.HandleWebAdminSettingsGet(rec, httptest.NewRequest("GET", "/api/admin/settings", nil))
	require.Equal(t, 500, rec.Code)
	require.NotContains(t, rec.Body.String(), "vpn_apps")
	require.NotContains(t, rec.Body.String(), "database unavailable")
	require.NoError(t, mock.ExpectationsWereMet())
}
