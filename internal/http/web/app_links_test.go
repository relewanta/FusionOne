package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/applinks/incylink"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

type appLinkProfileService struct {
	service.IUserService
	target string
	trial  bool
}

func (s appLinkProfileService) GetProfileView(context.Context, uuid.UUID) (*service.ProfileView, error) {
	return &service.ProfileView{HasActiveVPN: true, HasBought: !s.trial, User: service.UserDTO{SubscriptionURL: s.target}}, nil
}

func TestProfileLinksRespectSavedSettings(t *testing.T) {
	for _, mode := range []string{"plain", "encrypted", "trial-encrypted", "settings-unavailable", "malformed-settings", "too-long"} {
		t.Run(mode, func(t *testing.T) {
			db, m, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			repo := repository.New(db)
			id := uuid.New()
			repo.User = &statusUserRepo{id: id}
			target := "https://vpn.example.test/api/sub/" + strings.Repeat("a", 64)
			if mode == "too-long" {
				target += strings.Repeat("b", 600)
			}
			encrypted := mode != "plain"
			apps := repository.DefaultVPNApps(nil)
			apps[0].EncryptedLinks = encrypted
			apps[1].EncryptedLinks = encrypted
			data, err := json.Marshal(apps)
			require.NoError(t, err)
			if mode == "malformed-settings" {
				data = []byte(`[{"encrypted_links":`)
			}
			q := m.ExpectQuery("SELECT key, value FROM settings")
			if mode == "settings-unavailable" {
				q.WillReturnError(errors.New("unavailable"))
			} else {
				q.WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).AddRow("vpn_apps", string(data)).AddRow("app_name", "Калитка VPN"))
			}
			if mode != "settings-unavailable" && mode != "malformed-settings" {
				m.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM user_legal_acceptances").WithArgs(id, sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
				m.ExpectQuery("SELECT days,devices,attempts,last_error,error_code,bypass_bytes").WithArgs(id).WillReturnError(sql.ErrNoRows)
			}
			h := &Handler{cfg: &config.Config{}, repo: repo, services: &service.Services{User: appLinkProfileService{target: target, trial: mode == "trial-encrypted"}}}
			req := httptest.NewRequest("GET", "/api/user/me", nil)
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserClaimsContextKey, &auth.UserClaims{UserID: id}))
			rec := httptest.NewRecorder()
			h.HandleGetMe(rec, req)
			require.Equal(t, "no-store, private", rec.Header().Get("Cache-Control"))
			if mode == "settings-unavailable" || mode == "malformed-settings" {
				require.Equal(t, 503, rec.Code)
				require.NotContains(t, rec.Body.String(), target)
			} else {
				require.Equal(t, 200, rec.Code)
				var view service.ProfileView
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &view))
				if mode == "trial-encrypted" {
					require.False(t, view.HasBought)
					require.True(t, view.HasActiveVPN)
				}
				require.Equal(t, target, view.User.SubscriptionURL, "canonical URL stays stable")
				require.Equal(t, target, view.User.AppLinks["v2raytun"].CopyURL)
				if mode == "too-long" {
					require.Empty(t, view.User.AppLinks["happ"].CopyURL)
					require.Empty(t, view.User.AppLinks["happ"].ImportURL)
					require.NotEmpty(t, view.User.AppLinks["happ"].Error)
				}
				incy := view.User.AppLinks["incy"]
				require.Equal(t, encrypted, incy.Encrypted)
				if encrypted {
					decoded, err := incylink.DecryptLink(incy.CopyURL)
					require.NoError(t, err)
					require.Equal(t, target, decoded.URL)
					if mode != "too-long" {
						require.True(t, strings.HasPrefix(view.User.AppLinks["happ"].ImportURL, "happ://crypt4/"))
					}
				} else {
					require.Equal(t, target, incy.CopyURL)
				}
			}
			require.NoError(t, m.ExpectationsWereMet())
		})
	}
}

func TestRedirectEncryptionAndSettingsFailure(t *testing.T) {
	for _, mode := range []string{"happ", "incy", "unavailable", "open-only"} {
		t.Run(mode, func(t *testing.T) {
			h, m := setupRedirectTestEnv(t)
			q := m.ExpectQuery("SELECT key, value FROM settings")
			if mode == "unavailable" {
				q.WillReturnError(errors.New("offline"))
			} else {
				q.WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).AddRow("vpn_apps", `[{"id":"happ","scheme":"happ://add/","encrypted_links":true},{"id":"incy","scheme":"incy://add/","encrypted_links":true}]`))
			}
			app := mode
			if mode == "unavailable" || mode == "open-only" {
				app = "happ"
			}
			target := "https://vpn.example.test/api/sub/token"
			path := "/api/redirect?app=" + app + "&url=" + url.QueryEscape(target)
			if mode == "open-only" {
				path += "&open=1"
			}
			rec := httptest.NewRecorder()
			h.HandleAppRedirect(rec, httptest.NewRequest("GET", path, nil))
			if mode == "unavailable" {
				require.Equal(t, 503, rec.Code)
			} else {
				require.Equal(t, 200, rec.Code)
				require.Equal(t, "no-store, private", rec.Header().Get("Cache-Control"))
				require.NotContains(t, rec.Body.String(), target)
				if mode == "open-only" {
					require.NotContains(t, rec.Body.String(), "crypt4/")
				} else {
					require.Contains(t, rec.Body.String(), app+"://crypt")
				}
			}
			require.NoError(t, m.ExpectationsWereMet())
		})
	}
}
