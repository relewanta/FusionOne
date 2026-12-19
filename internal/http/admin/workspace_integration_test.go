package admin

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func adminTestDB(t *testing.T) (*sql.DB, *repository.Repository) {
	t.Helper()
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set")
	}
	base, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	// Packages apply migrations concurrently. Keep the shared extension in public,
	// outside the temporary schemas that individual tests drop.
	func() {
		connection, err := base.Conn(context.Background())
		require.NoError(t, err)
		defer connection.Close()
		_, err = connection.ExecContext(context.Background(), "SELECT pg_advisory_lock(922022001)")
		require.NoError(t, err)
		defer connection.ExecContext(context.Background(), "SELECT pg_advisory_unlock(922022001)")
		_, err = connection.ExecContext(context.Background(), "CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public")
		require.NoError(t, err)
	}()
	schema := "admin_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = base.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = base.Exec("DROP SCHEMA " + schema + " CASCADE"); _ = base.Close() })
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	query := parsed.Query()
	query.Set("search_path", schema+",public")
	parsed.RawQuery = query.Encode()
	db, err := sql.Open("postgres", parsed.String())
	require.NoError(t, err)
	db.SetMaxOpenConns(12)
	t.Cleanup(func() { db.Close() })
	files, err := filepath.Glob("../../db/migrations/*.sql")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)
		_, err = db.Exec(string(raw))
		require.NoError(t, err, file)
	}
	return db, repository.New(db)
}

func TestAdminWorkspaceSQLMailingQueueReplay(t *testing.T) {
	redisAddr := os.Getenv("INTEGRATION_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set")
	}
	_, repo := adminTestDB(t)
	owner := &repository.AdminUser{Login: "mailing-owner", PasswordHash: "unused", Name: "Fixture", Role: "admin"}
	require.NoError(t, repo.AdminUser.Create(context.Background(), owner))
	ownerCtx := actor.WithContext(context.Background(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(owner.ID), Role: owner.Role})
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: redisAddr})
	defer client.Close()
	inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: redisAddr})
	defer inspector.Close()
	h := &Handler{repo: repo, asynqClient: client}
	key := uuid.NewString()
	body := `{"text":"<b>Новости</b><img src=x onerror=bad()>","request_id":"` + key + `"}`
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		h.HandleWebAdminMailing(rec, httptest.NewRequest("POST", "/api/admin/mailing", strings.NewReader(body)).WithContext(ownerCtx))
		require.Equal(t, 200, rec.Code, rec.Body.String())
	}
	rows, err := repo.AdminMailings(context.Background())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "<b>Новости</b>", rows[0].Text)
	taskID := fmt.Sprintf("admin-mailing-%d", rows[0].ID)
	info, err := inspector.GetTaskInfo("default", taskID)
	require.NoError(t, err)
	require.Equal(t, "mailing:process", info.Type)
	require.NoError(t, inspector.DeleteTask("default", taskID))
}
func TestAdminWorkspaceSQLFilteringAndConditionalUpdates(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	for i := 0; i < 25; i++ {
		_, err := db.Exec("INSERT INTO users(id,email,is_active,expire_at,devices_count) VALUES($1,$2,TRUE,NOW()+INTERVAL '30 days',3)", uuid.New(), fmt.Sprintf("active_%02d@example.test", i))
		require.NoError(t, err)
	}
	_, err := db.Exec("INSERT INTO users(id,email,is_active,expire_at) VALUES($1,'expired@example.test',TRUE,NOW()-INTERVAL '1 day'),($2,'disabled@example.test',FALSE,NOW()+INTERVAL '30 days')", uuid.New(), uuid.New())
	require.NoError(t, err)
	rows, total, err := repo.User.GetAdminUsers(ctx, "", 5, 0, "active")
	require.NoError(t, err)
	require.Equal(t, 25, total)
	require.Len(t, rows, 5)
	rows, total, err = repo.User.GetAdminUsers(ctx, "", 20, 0, "inactive")
	require.NoError(t, err)
	require.Equal(t, 2, total)
	require.Len(t, rows, 2)
	rows, total, err = repo.User.GetAdminUsers(ctx, "active_01", 20, 0, "all")
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Len(t, rows, 1)
	user, err := repo.User.GetByID(ctx, rows[0].ID)
	require.NoError(t, err)
	next := sql.NullTime{Time: user.ExpireAt.Time.Add(24 * time.Hour), Valid: true}
	changed, err := repo.CompareUserExpiry(ctx, user.ID, next, user.ExpireAt)
	require.NoError(t, err)
	require.True(t, changed)
	changed, err = repo.CompareUserExpiry(ctx, user.ID, sql.NullTime{Time: time.Now(), Valid: true}, user.ExpireAt)
	require.NoError(t, err)
	require.False(t, changed, "stale form must not overwrite a renewal")
	changed, err = repo.CompareUserDevices(ctx, user.ID, 5, 3)
	require.NoError(t, err)
	require.True(t, changed)
	changed, err = repo.CompareUserDevices(ctx, user.ID, 1, 3)
	require.NoError(t, err)
	require.False(t, changed)
}

func TestAdminPromoDisablePreservesUsageHistory(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	userID := uuid.New()
	_, err := db.Exec("INSERT INTO users(id,email) VALUES($1,'promo-history@example.test')", userID)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO promocodes(code,promo_type,reward_value,max_uses,current_uses) VALUES('WELCOME','days',7,100,1)")
	require.NoError(t, err)
	require.NoError(t, repo.Promocode.RecordUserUsage(ctx, userID, "WELCOME"))
	h := &Handler{repo: repo}
	get := httptest.NewRecorder()
	h.HandleWebAdminPromos(get, httptest.NewRequest("GET", "/api/admin/promocodes?status=active", nil))
	require.Equal(t, 200, get.Code)
	require.Contains(t, get.Body.String(), "WELCOME")
	require.Contains(t, get.Body.String(), `"expires_at":null`)
	rec := httptest.NewRecorder()
	ownerCtx := nativeOwnerContext(t, repo)
	currentPromo, err := repo.Promocode.GetForUpdate(ctx, "WELCOME")
	require.NoError(t, err)
	revision, err := repo.OwnerPromoRevision(ctx, currentPromo)
	require.NoError(t, err)
	request := httptest.NewRequest("DELETE", "/api/admin/promocodes?code="+url.QueryEscape("WELCOME"), nil).WithContext(ownerCtx)
	request.Header.Set("If-Match", revision)
	h.HandleWebAdminPromos(rec, request)
	require.Equal(t, 200, rec.Code)
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM user_promocodes WHERE code='WELCOME'").Scan(&count))
	require.Equal(t, 1, count)
	promo, err := repo.Promocode.GetForUpdate(ctx, "WELCOME")
	require.NoError(t, err)
	require.True(t, promo.ExpiresAt.Valid)
	require.False(t, promo.ExpiresAt.Time.After(time.Now()))
	require.Equal(t, 1, promo.CurrentUses)
}
func TestAdminWorkspaceSQLProtectsConcurrentTeamDeletion(t *testing.T) {
	db, repo := adminTestDB(t)
	_, err := db.Exec("INSERT INTO admin_users(id,login,password_hash,role,name,telegram_id) VALUES(1001,'owner-one','hash','admin','One',1001),(1002,'owner-two','hash','admin','Two',1002)")
	require.NoError(t, err)
	require.ErrorIs(t, repo.DeleteAdminProtected(context.Background(), 1001, 1001), repository.ErrAdminAccessProtected)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, pair := range [][2]int{{1001, 1002}, {1002, 1001}} {
		wg.Add(1)
		go func(actor, target int) {
			defer wg.Done()
			<-start
			results <- repo.DeleteAdminProtected(context.Background(), actor, target)
		}(pair[0], pair[1])
	}
	close(start)
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else {
			require.ErrorIs(t, err, repository.ErrAdminAccessProtected)
		}
	}
	require.Equal(t, 1, success)
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM admin_users WHERE id IN(1001,1002)").Scan(&count))
	require.Equal(t, 1, count)
}
func saveSettingsRequest(t *testing.T, h *Handler, ctx context.Context, data repository.AppSettings, revision string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(struct {
		repository.AppSettings
		ExpectedRevision string `json:"expected_revision"`
	}{data, revision})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h.HandleWebAdminSettingsSave(rec, httptest.NewRequest("POST", "/api/admin/settings_save", bytes.NewReader(body)).WithContext(ctx))
	return rec
}
func TestAdminWorkspaceSQLSettingsAtomicityAndConflicts(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := nativeOwnerContext(t, repo)
	h := &Handler{cfg: &config.Config{}, repo: repo}
	initial, err := repository.LoadSettings(ctx, repo.Settings, h.cfg)
	require.NoError(t, err)
	revision := nativeOwnerRevision(t, h, ctx, "settings", "singleton", settingsRecord(initial).Revision)
	update := initial
	update.AppName = "First update"
	rec := saveSettingsRequest(t, h, ctx, update, revision)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	stale := initial
	stale.AppName = "Stale update"
	rec = saveSettingsRequest(t, h, ctx, stale, revision)
	require.Equal(t, 409, rec.Code)
	current, err := repository.LoadSettings(ctx, repo.Settings, h.cfg)
	require.NoError(t, err)
	require.Equal(t, "First update", current.AppName)
	_, err = db.Exec("ALTER TABLE settings ADD CONSTRAINT admin_test_fail CHECK(key <> 'support_channel' OR value <> 'both')")
	require.NoError(t, err)
	failed := current
	failed.AppName = "Must roll back"
	failed.SupportChannel = "both"
	rec = saveSettingsRequest(t, h, ctx, failed, nativeOwnerRevision(t, h, ctx, "settings", "singleton", settingsRecord(current).Revision))
	require.Equal(t, 500, rec.Code)
	after, err := repository.LoadSettings(ctx, repo.Settings, h.cfg)
	require.NoError(t, err)
	require.Equal(t, "First update", after.AppName)
	require.Equal(t, current.SupportChannel, after.SupportChannel)
	_, err = db.Exec("ALTER TABLE settings DROP CONSTRAINT admin_test_fail")
	require.NoError(t, err)
	concurrentRevision := nativeOwnerRevision(t, h, ctx, "settings", "singleton", settingsRecord(after).Revision)
	// The same revision can be committed by only one concurrent writer.
	results := make(chan int, 2)
	var wg sync.WaitGroup
	for _, name := range []string{"Concurrent A", "Concurrent B"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			data := after
			data.AppName = name
			results <- saveSettingsRequest(t, h, ctx, data, concurrentRevision).Code
		}(name)
	}
	wg.Wait()
	close(results)
	statuses := []int{}
	for code := range results {
		statuses = append(statuses, code)
	}
	require.ElementsMatch(t, []int{200, 409}, statuses)
}
func TestAdminWorkspaceSQLMailingKeysAndAudit(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	key := uuid.New()
	first, err := repo.CreateAdminMailing(ctx, key, "<b>News</b>", "")
	require.NoError(t, err)
	again, err := repo.CreateAdminMailing(ctx, key, "<b>News</b>", "")
	require.NoError(t, err)
	require.Equal(t, first.ID, again.ID)
	_, err = repo.CreateAdminMailing(ctx, key, "Different text", "")
	require.ErrorIs(t, err, repository.ErrMailingRequestConflict)
	rows, err := repo.AdminMailings(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, key.String(), rows[0].RequestID)
	h := &Handler{repo: repo}
	claims := &auth.AdminClaims{ID: 7, Login: "operator", Role: "admin"}
	req := httptest.NewRequest("POST", "/api/admin/set_devices", strings.NewReader(`{"password":"never log this"}`))
	req = req.WithContext(context.WithValue(req.Context(), middleware.ClaimsContextKey, claims))
	rec := httptest.NewRecorder()
	h.Audited(func(w http.ResponseWriter, r *http.Request) { setAuditSubject(r, "test-user-id"); w.WriteHeader(409) })(rec, req)
	events, err := repo.AdminAudit(ctx, 0)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Equal(t, 409, events[0].StatusCode)
	require.Equal(t, "operator", events[0].ActorLogin)
	require.Equal(t, "test-user-id", events[0].SubjectID)
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM admin_audit_events").Scan(&count))
	require.Equal(t, 1, count)
}
