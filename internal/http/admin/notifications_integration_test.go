package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"testing"
)

func TestNotificationScenarioSaveIsAtomicAndRejectsStaleEditors(t *testing.T) {
	db, repo := adminTestDB(t)
	_, err := db.Exec(`CREATE TABLE quota_exhaustion_notifications (
		user_id uuid NOT NULL, identity_id uuid NOT NULL, restore_epoch uuid NOT NULL,
		identity_epoch bigint NOT NULL, quota_generation bigint NOT NULL, credited_bytes bigint NOT NULL,
		original_due_at timestamptz NOT NULL, next_attempt_at timestamptz NOT NULL,
		attempts bigint NOT NULL DEFAULT 0, delivered_at timestamptz, cancelled_at timestamptz,
		PRIMARY KEY(identity_id,identity_epoch,quota_generation))`)
	require.NoError(t, err)
	h := &Handler{repo: repo}
	ctx := nativeOwnerContext(t, repo)
	scenarios, err := repo.NotificationScenarios(ctx)
	require.NoError(t, err)
	revision, err := repo.OwnerNotificationsRevision(ctx, scenarios)
	require.NoError(t, err)
	scenarios[0].Body = "Changed message"
	scenarios[len(scenarios)-1].Revision = 9999
	body, _ := json.Marshal(map[string]any{"scenarios": scenarios, "expected_revision": revision})
	rec := httptest.NewRecorder()
	h.HandleNotificationScenarios(rec, httptest.NewRequest("PUT", "/api/admin/notifications/scenarios", bytes.NewReader(body)).WithContext(ctx))
	require.Equal(t, 409, rec.Code, rec.Body.String())
	actual, err := repo.NotificationScenarios(ctx)
	require.NoError(t, err)
	require.NotEqual(t, "Changed message", actual[0].Body, "a conflicting last row rolls back all changes")
	body, _ = json.Marshal(map[string]any{"scenarios": actual, "expected_revision": revision})
	rec = httptest.NewRecorder()
	h.HandleNotificationScenarios(rec, httptest.NewRequest("PUT", "/api/admin/notifications/scenarios", bytes.NewReader(body)).WithContext(ctx))
	require.Equal(t, 200, rec.Code, rec.Body.String())
	rec = httptest.NewRecorder()
	h.HandleNotifications(rec, httptest.NewRequest("GET", "/api/admin/notifications?status=pending", nil))
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "marketing_subscribers")
}
func TestNotificationPreferencesUseAuthenticatedOwner(t *testing.T) {
	db, repo := adminTestDB(t)
	id, other := uuid.New(), uuid.New()
	_, err := db.Exec(`INSERT INTO users(id) VALUES($1),($2)`, id, other)
	require.NoError(t, err)
	cfg := &config.Config{JWTUserSecret: "test-secret"}
	h := web.NewHandler(cfg, repo, nil, nil, nil, nil, nil, nil, nil)
	token, err := auth.GenerateUserJWT(cfg.JWTUserSecret, id, "")
	require.NoError(t, err)
	p := repository.DefaultNotificationPreferences()
	p.Marketing = true
	body, _ := json.Marshal(p)
	req := httptest.NewRequest("PUT", "/api/user/notifications", bytes.NewReader(body))
	req.AddCookie(&http.Cookie{Name: "user_token", Value: token})
	rec := httptest.NewRecorder()
	middleware.UserAuth(cfg.JWTUserSecret, h.HandleNotificationPreferences)(rec, req)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	allowed, err := repo.MarketingAllowed(context.Background(), id)
	require.NoError(t, err)
	require.True(t, allowed)
	allowed, err = repo.MarketingAllowed(context.Background(), other)
	require.NoError(t, err)
	require.False(t, allowed)
	// Replaying the old editor revision cannot overwrite saved preferences.
	req = httptest.NewRequest("PUT", "/api/user/notifications", bytes.NewReader(body))
	req.AddCookie(&http.Cookie{Name: "user_token", Value: token})
	rec = httptest.NewRecorder()
	middleware.UserAuth(cfg.JWTUserSecret, h.HandleNotificationPreferences)(rec, req)
	require.Equal(t, 409, rec.Code)
}
