package admin

import (
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOwnerUserAccessRequiresSelectedRevision(t *testing.T) {
	h := &Handler{}
	for _, kind := range []string{"days", "devices"} {
		body := `{"user_id":"00000000-0000-4000-8000-000000000001","reason":"valid reason",` + `"` + kind + `":1}`
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/admin/fixture", strings.NewReader(body))
		if kind == "days" {
			h.HandleWebAdminAddDays(w, r)
		} else {
			h.HandleWebAdminSetDevices(w, r)
		}
		require.Equal(t, 428, w.Code, "must fail before SQL/network calls")
	}
}
