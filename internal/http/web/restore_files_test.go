package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/storage"
	"remnawave-fusion/internal/testutil"
)

func TestRestoreFileHTTPActualBackendCookieAndNativeTicketEpoch(t *testing.T) {
	runRestoreFileBackend(t, "local")
}
func runRestoreFileBackend(t *testing.T, backend string) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	db := testutil.Postgres(t)
	repo := repository.New(db)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	now := time.Now().UTC().Truncate(time.Second)
	epoch := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
	require.NoError(t, err)
	skew := time.Second
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	clock := func() time.Time { return now }
	otp, err := service.NewRestoreOTP(service.NewAuthService(repo, sm, &sessionOTPCapture{}, nil), reader, clock)
	require.NoError(t, err)
	key := "synthetic-file-backend-signing-key"
	cfg := &config.Config{JWTUserSecret: key, JWTAdminSecret: key}

	t.Chdir(t.TempDir())
	manager, err := storage.NewManager(cfg)
	require.NoError(t, err)
	data := []byte("private fixture photo bytes")
	_, err = manager.UploadFile(t.Context(), backend, "support/fixture.png", bytes.NewReader(data), int64(len(data)), "image/png")
	require.NoError(t, err)
	file := &repository.File{ID: "restore-file", OriginalFilename: "fixture.png", MimeType: "image/png", StorageBackend: backend, StorageKey: "support/fixture.png", Size: int64(len(data))}
	require.NoError(t, repo.File.Create(t.Context(), file))
	owner, err := repo.User.EnsureUserEmail(t.Context(), uuid.NewString()+"@example.test")
	require.NoError(t, err)
	require.NoError(t, repo.Ticket.Create(t.Context(), "restore-ticket", owner.ID))
	require.NoError(t, repo.Ticket.CreateMessage(t.Context(), &repository.TicketMessage{TicketID: "restore-ticket", SenderType: "user", SenderID: owner.ID.String(), MediaType: "photo", MediaFileID: file.ID}))
	h := NewHandler(cfg, repo, nil, nil, nil, sm, nil, manager, nil)
	h, err = h.WithR1RestoreSessions(reader, otp, clock)
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/files/{id}", h.HandleGetFile)
	get := func(query, token string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/files/restore-file"+query, nil)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "user_token", Value: token})
		}
		mux.ServeHTTP(w, r)
		return w
	}
	p, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	token, err := p.IssueUser(key, owner.ID, "", now, time.Hour)
	require.NoError(t, err)
	w := get("", token)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, data, w.Body.Bytes())
	w = get("?download=link", token)
	require.Equal(t, 200, w.Code)
	var link map[string]string
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &link))
	native := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w = native(link["url"])
	require.Equal(t, 200, w.Code)
	require.Equal(t, data, w.Body.Bytes())
	other, err := repo.User.EnsureUserEmail(t.Context(), uuid.NewString()+"@example.test")
	require.NoError(t, err)
	var adminID int
	require.NoError(t, db.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES($1,'fixture','admin','Synthetic') RETURNING id`, uuid.NewString()).Scan(&adminID))
	legacyAdmin, err := auth.GenerateJWT(key, adminID, "fixture", "admin")
	require.NoError(t, err)
	otherToken, err := p.IssueUser(key, other.ID, "", now, time.Hour)
	require.NoError(t, err)
	both := httptest.NewRequest("GET", "/api/files/restore-file", nil)
	both.AddCookie(&http.Cookie{Name: "admin_token", Value: legacyAdmin})
	both.AddCookie(&http.Cookie{Name: "user_token", Value: otherToken})
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, both)
	require.Equal(t, 401, w.Code)
	require.NotContains(t, w.Body.String(), string(data))
	require.Equal(t, "no-store, private", w.Header().Get("Cache-Control"))
	old, err := auth.GenerateUserJWT(key, owner.ID, "")
	require.NoError(t, err)
	require.Equal(t, 401, get("", old).Code)
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1 WHERE singleton`, uuid.NewString())
	require.NoError(t, err)
	require.Equal(t, 401, get("", token).Code)
	w = native(link["url"])
	require.Equal(t, 403, w.Code)
	require.NotContains(t, w.Body.String(), string(data))
	p, err = reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	token, err = p.IssueUser(key, owner.ID, "", now, time.Hour)
	require.NoError(t, err)
	require.Equal(t, 200, get("", token).Code)
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	require.NoError(t, err)
	require.Equal(t, 503, get("", token).Code)
}
