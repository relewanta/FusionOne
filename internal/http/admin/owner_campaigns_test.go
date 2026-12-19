package admin

import (
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOwnerCampaignRequiresPreconditionsBeforeSQL(t *testing.T) {
	h := &Handler{}
	cases := []struct {
		method, path, body string
		kind               string
	}{
		{"DELETE", "/api/admin/promocodes?code=SYNTHETIC_17", "", "promo"},
		{"PUT", "/api/admin/promocodes", `{"code":"SYNTHETIC_17","all_tariffs":true}`, "promo"},
		{"DELETE", "/api/admin/support/templates?id=1", "", "template"},
		{"PUT", "/api/admin/notifications/scenarios", `{"scenarios":[{"id":"expiry_72h"}]}`, "notifications"},
	}
	for _, c := range cases {
		t.Run(c.method+c.kind, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			switch c.kind {
			case "promo":
				h.HandleWebAdminPromos(w, r)
			case "template":
				h.HandleWebAdminSupportTemplates(w, r)
			case "notifications":
				h.HandleNotificationScenarios(w, r)
			}
			require.Equal(t, 428, w.Code)
		})
	}
}
