package admin

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"strings"
	"testing"
)

func TestOwnerOperationPreconditionsBeforeSQL(t *testing.T) {
	h := &Handler{}
	for _, kind := range []string{"logo", "bypass", "team"} {
		t.Run(kind, func(t *testing.T) {
			path, method, body := "/api/admin/bypass", "POST", `{"enabled":false,"squad_ids":[]}`
			if kind == "logo" {
				path = "/api/admin/logo"
				raw, err := json.Marshal(map[string]string{"logo_base64": syntheticLogo(t, 30)})
				require.NoError(t, err)
				body = string(raw)
			}
			if kind == "team" {
				path = "/api/admin/team?id=8"
				method = "DELETE"
				body = ""
			}
			r := httptest.NewRequest(method, path, strings.NewReader(body))
			r = r.WithContext(context.WithValue(r.Context(), middleware.ClaimsContextKey, &auth.AdminClaims{ID: 7, Role: "admin"}))
			w := httptest.NewRecorder()
			switch kind {
			case "logo":
				h.HandleWebAdminSetLogo(w, r)
			case "bypass":
				h.HandleBypassConfig(w, r)
			case "team":
				h.HandleWebAdminTeam(w, r)
			}
			require.Equal(t, 428, w.Code)
		})
	}
}

type failingOwnerBypass struct{ service.IBypassService }

func (failingOwnerBypass) SaveOwnerConfig(context.Context, repository.BypassConfig, string) error {
	return errors.New("PRIVATE_UPSTREAM_TOKEN_AND_URL")
}

type failingOwnerAdmin struct{ service.IAdminService }

func (failingOwnerAdmin) CreateOwnerTeamMember(context.Context, string, string, string, string, int64) error {
	return errors.New("PRIVATE_STORAGE_AND_CREDENTIAL")
}
func TestOwnerOperationInternalErrorsStayOpaque(t *testing.T) {
	h := &Handler{services: &service.Services{Bypass: failingOwnerBypass{}, Admin: failingOwnerAdmin{}}}
	for _, kind := range []string{"bypass", "team"} {
		t.Run(kind, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/api/admin/fixture", strings.NewReader(`{"expected_revision":"synthetic"}`))
			if kind == "bypass" {
				h.HandleBypassConfig(w, r)
			} else {
				r = httptest.NewRequest("POST", "/api/admin/team", strings.NewReader(`{"login":"synthetic"}`))
				h.HandleWebAdminTeam(w, r)
			}
			require.Equal(t, 500, w.Code)
			require.NotContains(t, w.Body.String(), "PRIVATE_")
		})
	}
}
