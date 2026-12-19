package http

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/logger"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
)

func TestFullLogsHTTPCurrentRoleAndExplicitPermissionSQL(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	var id int
	require.NoError(t, db.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES('fixture-log-admin','fixture-hash','admin','fixture') RETURNING id`).Scan(&id))
	cfg := &config.Config{JWTAdminSecret: "synthetic-log-route-secret", LogReadAdminIDs: strconv.Itoa(id)}
	store, err := logger.OpenManagedLogs(filepath.Join(t.TempDir(), "private-logs"), func() time.Time { return time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC) })
	require.NoError(t, err)
	defer store.Close()
	slog.New(store.Handler(slog.LevelInfo)).Info("synthetic route log")
	h := admin.NewHandler(cfg, repo, nil, nil, nil, nil)
	h.SetManagedLogs(store)
	mux := http.NewServeMux()
	registerAdminRoutes(mux, h, cfg, repo.AdminUser)
	token, err := auth.GenerateJWT(cfg.JWTAdminSecret, id, "fixture-log-admin", "admin")
	require.NoError(t, err)
	send := func(signed bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/admin/logs?class=app", nil)
		if signed {
			r.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 401, send(false).Code)
	w := send(true)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "synthetic route log")
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	cfg.LogReadAdminIDs = ""
	require.Equal(t, 403, send(true).Code)
	cfg.LogReadAdminIDs = strconv.Itoa(id)
	_, err = db.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, id)
	require.NoError(t, err)
	require.Equal(t, 403, send(true).Code, "old admin cookie cannot override current support role")
}
