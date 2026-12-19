package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/storage"
	"testing"
	"time"
)

func TestSupportDownloadAuthorizationFilenameAndNativeManager(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	owner, other := supportUser(t, db), supportUser(t, db)
	t.Chdir(t.TempDir())
	cfg := &config.Config{JWTUserSecret: "test-only-download", JWTAdminSecret: "test-only-admin"}
	manager, err := storage.NewManager(cfg)
	require.NoError(t, err)
	data := []byte("private photo bytes: direct and ranged download")
	_, err = manager.UploadFile(ctx, "local", "support/image.png", bytes.NewReader(data), int64(len(data)), "image/png")
	require.NoError(t, err)
	file := &repository.File{ID: "image-one", OriginalFilename: "Снимок экрана.png", MimeType: "image/png", StorageBackend: "local", StorageKey: "support/image.png", Size: int64(len(data))}
	require.NoError(t, repo.File.Create(ctx, file))
	require.NoError(t, repo.Ticket.Create(ctx, "ticket-one", owner))
	require.NoError(t, repo.Ticket.CreateMessage(ctx, &repository.TicketMessage{TicketID: "ticket-one", SenderType: "user", SenderID: owner.String(), MediaType: "photo", MediaFileID: file.ID}))
	messages, _, err := repo.SupportMessagesPage(ctx, &owner, "", 0)
	require.NoError(t, err)
	require.Len(t, messages, 1)
	require.Equal(t, file.OriginalFilename, messages[0].MediaFileName)
	require.Equal(t, file.Size, messages[0].MediaFileSize)
	admin := &repository.AdminUser{Login: "support-download", PasswordHash: "not-used", Role: "moderator", Name: "Оператор"}
	require.NoError(t, repo.AdminUser.Create(ctx, admin))
	admin, err = repo.AdminUser.GetByLogin(ctx, admin.Login)
	require.NoError(t, err)
	adminToken, err := auth.GenerateJWT(cfg.JWTAdminSecret, admin.ID, admin.Login, admin.Role)
	require.NoError(t, err)
	ownerToken, err := auth.GenerateUserJWT(cfg.JWTUserSecret, owner, "")
	require.NoError(t, err)
	otherToken, err := auth.GenerateUserJWT(cfg.JWTUserSecret, other, "")
	require.NoError(t, err)
	h := web.NewHandler(cfg, repo, nil, nil, nil, nil, nil, manager, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/files/{id}", h.HandleGetFile)
	server := httptest.NewServer(middleware.RequestTimeouts(time.Second)(mux))
	defer server.Close()
	get := func(path, cookie, token, rangeHeader string) *http.Response {
		req, err := http.NewRequest("GET", server.URL+path, nil)
		require.NoError(t, err)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: cookie, Value: token})
		}
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		response, err := server.Client().Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { response.Body.Close() })
		return response
	}
	for _, session := range [][2]string{{"user_token", ownerToken}, {"admin_token", adminToken}} {
		r := get("/api/files/image-one?download=1", session[0], session[1], "")
		require.Equal(t, 200, r.StatusCode)
		kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Disposition"))
		require.NoError(t, err)
		require.Equal(t, "attachment", kind)
		require.Equal(t, file.OriginalFilename, params["filename"])
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Equal(t, data, body)
	}
	require.Equal(t, 401, get("/api/files/image-one?download=1", "", "", "").StatusCode)
	require.Equal(t, 404, get("/api/files/image-one?download=link", "user_token", otherToken, "").StatusCode)
	preview := get("/api/files/image-one", "user_token", ownerToken, "")
	require.Contains(t, preview.Header.Get("Content-Disposition"), "inline;")
	response := get("/api/files/image-one?download=link", "user_token", ownerToken, "")
	require.Equal(t, 200, response.StatusCode)
	var link struct {
		URL  string `json:"url"`
		Name string `json:"file_name"`
	}
	require.NoError(t, json.NewDecoder(response.Body).Decode(&link))
	require.Equal(t, file.OriginalFilename, link.Name)
	native := get(link.URL, "", "", "bytes=3-10")
	require.Equal(t, 206, native.StatusCode)
	body, err := io.ReadAll(native.Body)
	require.NoError(t, err)
	require.Equal(t, data[3:11], body)
	require.Equal(t, "*", native.Header.Get("Access-Control-Allow-Origin"))
	require.Equal(t, "no-store, private", native.Header.Get("Cache-Control"))
	parsed, err := url.Parse(link.URL)
	require.NoError(t, err)
	q := parsed.Query()
	parsed.Path = "/api/files/other-file"
	require.Equal(t, 403, get(parsed.String(), "", "", "").StatusCode)
	parsed.Path = "/api/files/image-one"
	q.Set("download", "link")
	parsed.RawQuery = q.Encode()
	require.Equal(t, 403, get(parsed.String(), "", "", "").StatusCode)
	expired, err := auth.GenerateFileDownload(cfg.JWTUserSecret, file.ID, time.Now().Add(-6*time.Minute))
	require.NoError(t, err)
	q.Set("download", "1")
	q.Set("ticket", expired)
	parsed.RawQuery = q.Encode()
	require.Equal(t, 403, get(parsed.String(), "", "", "").StatusCode)
	require.Equal(t, 401, get("/api/files/image-one?download=link", "user_token", adminToken, "").StatusCode)
}
