package admin

import (
	"encoding/base64"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminWorkspaceRejectsInvalidWritesBeforeDatabase(t *testing.T) {
	cases := []struct {
		name, body string
		handler    func(*Handler) http.HandlerFunc
	}{
		{"zero days", `{"user_id":"10000000-0000-4000-8000-000000000001","days":0}`, func(h *Handler) http.HandlerFunc { return h.HandleWebAdminAddDays }},
		{"excessive days", `{"user_id":"10000000-0000-4000-8000-000000000001","days":3651}`, func(h *Handler) http.HandlerFunc { return h.HandleWebAdminAddDays }},
		{"negative devices", `{"user_id":"10000000-0000-4000-8000-000000000001","devices":-1}`, func(h *Handler) http.HandlerFunc { return h.HandleWebAdminSetDevices }},
		{"eleven devices", `{"user_id":"10000000-0000-4000-8000-000000000001","devices":11}`, func(h *Handler) http.HandlerFunc { return h.HandleWebAdminSetDevices }},
		{"discount over 100", `{"code":"WELCOME","type":"discount","val":101,"uses":10,"exp_days":30}`, func(h *Handler) http.HandlerFunc { return h.HandleWebAdminPromos }},
		{"unknown reward", `{"code":"WELCOME","type":"wallet","val":10,"uses":10,"exp_days":30}`, func(h *Handler) http.HandlerFunc { return h.HandleWebAdminPromos }},
		{"unsupported automation", `{"name":"Unsafe","condition_type":"arbitrary","condition_value":30,"action_type":"add_days","action_value":3}`, func(h *Handler) http.HandlerFunc { return h.HandleWebAdminAutomations }},
		{"unsafe mailing button", `{"text":"hello","buttons":"Click | javascript:alert(1)"}`, func(h *Handler) http.HandlerFunc { return h.HandleWebAdminMailing }},
		{"SVG logo", `{"logo_base64":"` + base64.StdEncoding.EncodeToString([]byte(`<svg onload="alert(1)"></svg>`)) + `"}`, func(h *Handler) http.HandlerFunc { return h.HandleWebAdminSetLogo }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, _, mock := setupOwnerCatalogTestEnv(t)
			req := httptest.NewRequest("POST", "/api/admin/test", strings.NewReader(c.body))
			rec := httptest.NewRecorder()
			c.handler(h)(rec, req)
			require.Equal(t, 400, rec.Code)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
func TestAdminMailingDoesNotClaimSuccessWithoutQueue(t *testing.T) {
	h, _, mock := setupAdminAuthTestEnv(t)
	rec := httptest.NewRecorder()
	h.HandleWebAdminMailing(rec, httptest.NewRequest("POST", "/api/admin/mailing", strings.NewReader(`{"text":"hello"}`)))
	require.Equal(t, 503, rec.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAdminMailingHTMLCannotCarryActiveContent(t *testing.T) {
	clean, err := normalizeMailingHTML(`<b>Новости</b><img src="https://example.test/track" onerror="alert(1)"><script>secret()</script><svg><a onload="bad()">x</a></svg><a href="javascript:bad()">Ссылка</a><a href="https://example.test/?a=1&amp;b=2" onclick="bad()">Сайт</a>`)
	require.NoError(t, err)
	require.Contains(t, clean, "<b>Новости</b>")
	for _, forbidden := range []string{"<script", "<img", "<svg", "onload", "onclick", "onerror", "javascript:", "secret()"} {
		require.NotContains(t, clean, forbidden)
	}
	require.Contains(t, clean, `href="https://example.test/?a=1&amp;b=2"`)
}
