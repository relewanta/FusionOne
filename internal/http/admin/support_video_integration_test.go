package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/storage"
)

func TestSupportVideoHTTPStoresCompressedBytesAndReplaysSummary(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is required")
	}
	db, repo := adminTestDB(t)
	ctx := context.Background()
	user := supportUser(t, db)
	other := supportUser(t, db)
	_, err := db.Exec("INSERT INTO admin_users(id,login,password_hash,role,name) VALUES(101,'video-operator','test-only','admin','Operator')")
	require.NoError(t, err)
	t.Chdir(t.TempDir())
	cfg := &config.Config{JWTUserSecret: "test-only-video-user", JWTAdminSecret: "test-only-video-admin"}
	manager, err := storage.NewManager(cfg)
	require.NoError(t, err)
	require.NoError(t, repo.Settings.Set(ctx, "support_channel", "web"))
	support := service.NewSupportService(cfg, repo, manager)
	services := &service.Services{Support: support}
	h := web.NewHandler(cfg, repo, services, nil, nil, nil, nil, manager, nil)
	a := NewHandler(cfg, repo, services, nil, nil, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/user/support/messages", middleware.UserAuth(cfg.JWTUserSecret, h.HandleSendSupportMessage))
	mux.HandleFunc("POST /api/admin/support/reply", middleware.AdminAuth(cfg.JWTAdminSecret, a.HandleWebAdminSupportReply, repo.AdminUser))
	mux.HandleFunc("GET /api/files/{id}", h.HandleGetFile)
	server := httptest.NewServer(middleware.Timeout(15 * time.Second)(mux))
	defer server.Close()
	userToken, err := auth.GenerateUserJWT(cfg.JWTUserSecret, user, "")
	require.NoError(t, err)
	adminToken, err := auth.GenerateJWT(cfg.JWTAdminSecret, 101, "video-operator", "admin")
	require.NoError(t, err)
	dir := t.TempDir()
	source := filepath.Join(dir, "original.mp4")
	fixtureCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(fixtureCtx, "ffmpeg", "-hide_banner", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=24:duration=2", "-f", "lavfi", "-i", "sine=frequency=880:duration=2", "-c:v", "libx264", "-preset", "ultrafast", "-crf", "8", "-pix_fmt", "yuv420p", "-threads", "1", "-c:a", "aac", source).CombinedOutput()
	require.NoError(t, err, string(raw))
	for _, operator := range []bool{false, true} {
		name, endpoint, cookie, token, sender := "camera.mp4", "/api/user/support/messages", "user_token", userToken, "user"
		if operator {
			mov := filepath.Join(dir, "portrait.mov")
			raw, err = exec.CommandContext(fixtureCtx, "ffmpeg", "-v", "error", "-y", "-display_rotation", "90", "-i", source, "-c", "copy", mov).CombinedOutput()
			require.NoError(t, err, string(raw))
			source = mov
			name, endpoint, cookie, token, sender = "portrait.mov", "/api/admin/support/reply", "admin_token", adminToken, "admin"
		}
		original, err := os.ReadFile(source)
		require.NoError(t, err)
		key := uuid.NewString()
		upload := func() *repository.SupportAttachmentSummary {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			if operator {
				ticket, err := repo.Ticket.GetOpenByUserID(ctx, user)
				require.NoError(t, err)
				require.NoError(t, writer.WriteField("ticket_id", ticket.ID))
			}
			require.NoError(t, writer.WriteField("text", "Видео подключения"))
			part, err := writer.CreateFormFile("file", name)
			require.NoError(t, err)
			_, err = part.Write(original)
			require.NoError(t, err)
			require.NoError(t, writer.Close())
			req, err := http.NewRequest("POST", server.URL+endpoint, &body)
			require.NoError(t, err)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			req.Header.Set("Idempotency-Key", key)
			req.AddCookie(&http.Cookie{Name: cookie, Value: token})
			response, err := server.Client().Do(req)
			require.NoError(t, err)
			defer response.Body.Close()
			data, err := io.ReadAll(response.Body)
			require.NoError(t, err)
			require.Equal(t, 200, response.StatusCode, string(data))
			var result struct {
				Success    bool                                 `json:"success"`
				Attachment *repository.SupportAttachmentSummary `json:"attachment"`
			}
			require.NoError(t, json.Unmarshal(data, &result))
			require.True(t, result.Success)
			require.NotNil(t, result.Attachment)
			return result.Attachment
		}
		result := upload()
		require.EqualValues(t, len(original), result.OriginalSize)
		require.Less(t, result.StoredSize, int64(len(original)/2))
		require.Equal(t, "video/mp4", result.MimeType)
		if operator {
			require.Equal(t, "portrait.mp4", result.FileName)
		}
		var id, mediaType string
		require.NoError(t, db.QueryRow("SELECT media_file_id,media_type FROM ticket_messages WHERE sender_type=$1 AND request_key=$2", sender, key).Scan(&id, &mediaType))
		require.Equal(t, "video", mediaType)
		file, err := repo.File.GetByID(ctx, id)
		require.NoError(t, err)
		stored, err := os.ReadFile("data/uploads/" + file.StorageKey)
		require.NoError(t, err)
		require.EqualValues(t, len(stored), result.StoredSize)
		req, err := http.NewRequest("GET", server.URL+"/api/files/"+id, nil)
		require.NoError(t, err)
		req.AddCookie(&http.Cookie{Name: "user_token", Value: userToken})
		response, err := server.Client().Do(req)
		require.NoError(t, err)
		download, err := io.ReadAll(response.Body)
		response.Body.Close()
		require.NoError(t, err)
		require.Equal(t, 200, response.StatusCode)
		require.Equal(t, "video/mp4", response.Header.Get("Content-Type"))
		require.Equal(t, stored, download)
		if artifactDir := os.Getenv("SUPPORT_VIDEO_RESULT_DIR"); artifactDir != "" {
			require.NoError(t, os.MkdirAll(artifactDir, 0755))
			require.NoError(t, os.WriteFile(filepath.Join(artifactDir, sender+"-stored.mp4"), download, 0600))
		}
		require.Equal(t, result, upload(), "replay returns the same committed file summary")
		var count int
		require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM ticket_messages WHERE request_key=$1", key).Scan(&count))
		require.Equal(t, 1, count)
		require.Nil(t, repo.SupportAttachmentSummary(ctx, "user", other.String(), key, int64(len(original))), "summary is private to the sender")
		t.Logf("%s HTTP %d -> %d bytes; persisted metadata, disk, download and replay match", sender, len(original), len(download))
	}
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM files").Scan(&count))
	require.Equal(t, 2, count)
}
