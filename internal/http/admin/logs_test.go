package admin

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/logger"
	"remnawave-fusion/internal/middleware"
)

func TestFullLogsExplicitPermissionAndControlledErase(t *testing.T) {
	store, err := logger.OpenManagedLogs(filepath.Join(t.TempDir(), "private-logs"), func() time.Time { return time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC) })
	require.NoError(t, err)
	defer store.Close()
	slog.New(store.Handler(slog.LevelInfo)).Info("synthetic diagnostic")
	h := &Handler{cfg: &config.Config{LogReadAdminIDs: "7", LogEraseAdminIDs: "8"}, logs: store}
	for _, test := range []struct {
		id                 int
		role, method, body string
		status             int
	}{
		{7, "moderator", "GET", "", 403}, {9, "admin", "GET", "", 403}, {7, "admin", "GET", "", 200},
		{7, "admin", "POST", `{"class":"app","operation":"fixture-erase","confirm":"ERASE_CLASS"}`, 403},
		{8, "admin", "POST", `{"class":"app","operation":"fixture-erase","confirm":"ERASE_CLASS","id":"selective"}`, 400},
		{8, "admin", "POST", `{"class":"app","class":"error","operation":"fixture-erase","confirm":"ERASE_CLASS"}`, 400},
		{8, "admin", "POST", `{"class":"app","operation":"fixture-erase","confirm":"ERASE_CLASS"}`, 200},
	} {
		r := httptest.NewRequest(test.method, "/api/admin/logs?class=app", strings.NewReader(test.body))
		r = r.WithContext(context.WithValue(r.Context(), middleware.ClaimsContextKey, &auth.AdminClaims{ID: test.id, Role: test.role}))
		w := httptest.NewRecorder()
		if test.method == "GET" {
			h.HandleFullLogs(w, r)
		} else {
			h.HandleEraseLogs(w, r)
		}
		require.Equal(t, test.status, w.Code)
	}
	h.cfg.LogReadAdminIDs = "7,not-an-id"
	r := httptest.NewRequest("GET", "/api/admin/audit", nil)
	r = r.WithContext(context.WithValue(r.Context(), middleware.ClaimsContextKey, &auth.AdminClaims{ID: 7, Role: "admin"}))
	w := httptest.NewRecorder()
	h.HandleAdminAudit(w, r)
	require.Equal(t, 403, w.Code, "existing audit endpoint also requires separate permission")
}
