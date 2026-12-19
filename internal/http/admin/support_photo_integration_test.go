package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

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

func TestSupportPhotoHTTPOriginalUploadStoresAndDownloadsSmallerJPEG(t *testing.T) {
	for _, dimensions := range [][2]int{{2048, 1536}, {540, 9109}} {
		t.Run(fmt.Sprintf("%dx%d", dimensions[0], dimensions[1]), func(t *testing.T) {
			db, repo := adminTestDB(t)
			user := supportUser(t, db)
			t.Chdir(t.TempDir())
			cfg := &config.Config{JWTUserSecret: "test-only-photo-secret"}
			manager, err := storage.NewManager(cfg)
			require.NoError(t, err)
			require.NoError(t, repo.Settings.Set(context.Background(), "support_channel", "web"))
			support := service.NewSupportService(cfg, repo, manager)
			h := web.NewHandler(cfg, repo, &service.Services{Support: support}, nil, nil, nil, nil, manager, nil)
			mux := http.NewServeMux()
			mux.HandleFunc("POST /api/user/support/messages", middleware.UserAuth(cfg.JWTUserSecret, h.HandleSendSupportMessage))
			mux.HandleFunc("GET /api/files/{id}", h.HandleGetFile)
			server := httptest.NewServer(mux)
			defer server.Close()
			token, err := auth.GenerateUserJWT(cfg.JWTUserSecret, user, "")
			require.NoError(t, err)
			im := image.NewRGBA(image.Rect(0, 0, dimensions[0], dimensions[1]))
			seed := uint32(17)
			for i := 0; i < len(im.Pix); i += 4 {
				for c := range 3 {
					seed = seed*1664525 + 1013904223
					im.Pix[i+c] = byte(64 + (seed >> 25))
				}
				im.Pix[i+3] = 255
			}
			var original bytes.Buffer
			require.NoError(t, jpeg.Encode(&original, im, &jpeg.Options{Quality: 98}))
			require.Greater(t, original.Len(), 1<<20)
			key := uuid.NewString()
			upload := func() {
				var body bytes.Buffer
				writer := multipart.NewWriter(&body)
				part, err := writer.CreateFormFile("file", "android-photo.jpg")
				require.NoError(t, err)
				_, err = part.Write(original.Bytes())
				require.NoError(t, err)
				require.NoError(t, writer.Close())
				req, err := http.NewRequest("POST", server.URL+"/api/user/support/messages", &body)
				require.NoError(t, err)
				req.Header.Set("Content-Type", writer.FormDataContentType())
				req.Header.Set("Idempotency-Key", key)
				req.AddCookie(&http.Cookie{Name: "user_token", Value: token})
				response, err := server.Client().Do(req)
				require.NoError(t, err)
				defer response.Body.Close()
				raw, err := io.ReadAll(response.Body)
				require.NoError(t, err)
				require.Equal(t, 200, response.StatusCode, string(raw))
				var receipt struct {
					Message *repository.TicketMessage `json:"message"`
				}
				require.NoError(t, json.Unmarshal(raw, &receipt))
				require.NotNil(t, receipt.Message)
				require.NotZero(t, receipt.Message.ID)
				require.Empty(t, receipt.Message.Text, "media without caption must not acquire a service marker")
				require.Contains(t, receipt.Message.MediaFileID, "/api/files/")
			}
			upload() // Simulates an older/failed Mini App sending its full original JPEG.
			var id string
			require.NoError(t, db.QueryRow("SELECT media_file_id FROM ticket_messages WHERE sender_id=$1", user.String()).Scan(&id))
			file, err := repo.File.GetByID(context.Background(), id)
			require.NoError(t, err)
			require.Less(t, file.Size, int64(original.Len()/2))
			stored, err := os.ReadFile("data/uploads/" + file.StorageKey)
			require.NoError(t, err)
			require.EqualValues(t, len(stored), file.Size)
			req, err := http.NewRequest("GET", server.URL+"/api/files/"+id, nil)
			require.NoError(t, err)
			req.AddCookie(&http.Cookie{Name: "user_token", Value: token})
			response, err := server.Client().Do(req)
			require.NoError(t, err)
			defer response.Body.Close()
			downloaded, err := io.ReadAll(response.Body)
			require.NoError(t, err)
			require.Equal(t, 200, response.StatusCode, string(downloaded[:min(len(downloaded), 100)]))
			require.Equal(t, "image/jpeg", response.Header.Get("Content-Type"))
			require.Equal(t, stored, downloaded, "the actual authenticated download serves optimized bytes")
			decoded, err := jpeg.DecodeConfig(bytes.NewReader(downloaded))
			require.NoError(t, err)
			require.Equal(t, dimensions[0], decoded.Width)
			require.Equal(t, dimensions[1], decoded.Height)
			upload() // Same request key and original bytes must still be a no-op.
			var count int
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM files").Scan(&count))
			require.Equal(t, 1, count)
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM ticket_messages").Scan(&count))
			require.Equal(t, 1, count)
			t.Logf("multipart original %d bytes; persisted metadata, disk and authenticated GET %d bytes", original.Len(), len(downloaded))

		})
	}
}
