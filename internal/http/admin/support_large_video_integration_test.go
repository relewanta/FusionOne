package admin

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

func TestSupportVideoHTTPHundredMiBAndPrivateRange(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg required")
	}
	for _, hdr := range []bool{false, true} {
		t.Run(strconv.FormatBool(hdr), func(t *testing.T) {
			db, repo := adminTestDB(t)
			user := supportUser(t, db)
			t.Chdir(t.TempDir())
			cfg := &config.Config{JWTUserSecret: "test-only-large-video"}
			manager, err := storage.NewManager(cfg)
			require.NoError(t, err)
			require.NoError(t, repo.Settings.Set(context.Background(), "support_channel", "web"))
			h := web.NewHandler(cfg, repo, &service.Services{Support: service.NewSupportService(cfg, repo, manager)}, nil, nil, nil, nil, manager, nil)
			mux := http.NewServeMux()
			mux.HandleFunc("POST /api/user/support/messages", middleware.UserAuth(cfg.JWTUserSecret, h.HandleSendSupportMessage))
			mux.HandleFunc("GET /api/files/{id}", h.HandleGetFile)
			server := httptest.NewServer(middleware.RequestTimeouts(15 * time.Second)(mux))
			defer server.Close()
			token, err := auth.GenerateUserJWT(cfg.JWTUserSecret, user, "")
			require.NoError(t, err)
			file := filepath.Join(t.TempDir(), "source.mp4")
			args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "color=c=blue:size=640x360:rate=12:duration=1", "-c:v", "libx264", "-preset", "ultrafast", "-threads", "1"}
			if hdr {
				args = append(args, "-vf", "setparams=color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc")
			}
			args = append(args, "-movflags", "+faststart", file)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			output, err := exec.CommandContext(ctx, "ffmpeg", args...).CombinedOutput()
			require.NoError(t, err, string(output))
			clip, err := os.ReadFile(file)
			require.NoError(t, err)
			// A real MP4 plus a legal ISO-BMFF free box exercises the exact size boundary.
			original := make([]byte, service.SupportVideoLimit)
			copy(original, clip)
			binary.BigEndian.PutUint32(original[len(clip):], uint32(len(original)-len(clip)))
			copy(original[len(clip)+4:], "free")
			key := uuid.NewString()
			upload := func() *repository.SupportAttachmentSummary {
				reader, writer := io.Pipe()
				multipartWriter := multipart.NewWriter(writer)
				go func() {
					part, e := multipartWriter.CreateFormFile("file", "large.mp4")
					if e == nil {
						_, e = part.Write(original)
					}
					if e == nil {
						e = multipartWriter.Close()
					}
					_ = writer.CloseWithError(e)
				}()
				req, err := http.NewRequest("POST", server.URL+"/api/user/support/messages", reader)
				require.NoError(t, err)
				req.Header.Set("Content-Type", multipartWriter.FormDataContentType())
				req.Header.Set("Idempotency-Key", key)
				req.AddCookie(&http.Cookie{Name: "user_token", Value: token})
				response, err := server.Client().Do(req)
				require.NoError(t, err)
				defer response.Body.Close()
				data, err := io.ReadAll(response.Body)
				require.NoError(t, err)
				require.Equal(t, 200, response.StatusCode, string(data))
				var result struct {
					Attachment *repository.SupportAttachmentSummary `json:"attachment"`
				}
				require.NoError(t, json.Unmarshal(data, &result))
				require.NotNil(t, result.Attachment)
				return result.Attachment
			}
			result := upload()
			require.EqualValues(t, service.SupportVideoLimit, result.OriginalSize)
			if hdr {
				require.EqualValues(t, service.SupportVideoLimit, result.StoredSize)
			} else {
				require.Less(t, result.StoredSize, int64(1<<20))
			}
			require.Equal(t, result, upload(), "a retried 100 MiB request reuses its committed file")
			var id string
			require.NoError(t, db.QueryRow("SELECT media_file_id FROM ticket_messages WHERE request_key=$1", key).Scan(&id))
			req, err := http.NewRequest("GET", server.URL+"/api/files/"+id, nil)
			require.NoError(t, err)
			req.Header.Set("Range", "bytes=0-511")
			req.AddCookie(&http.Cookie{Name: "user_token", Value: token})
			response, err := server.Client().Do(req)
			require.NoError(t, err)
			part, err := io.ReadAll(response.Body)
			response.Body.Close()
			require.NoError(t, err)
			require.Equal(t, 206, response.StatusCode)
			require.Len(t, part, 512)
			require.Equal(t, "bytes 0-511/"+strconv.FormatInt(result.StoredSize, 10), response.Header.Get("Content-Range"))
			stored, err := repo.File.GetByID(context.Background(), id)
			require.NoError(t, err)
			disk, err := os.Open("data/uploads/" + stored.StorageKey)
			require.NoError(t, err)
			prefix := make([]byte, 512)
			_, err = io.ReadFull(disk, prefix)
			disk.Close()
			require.NoError(t, err)
			require.True(t, bytes.Equal(prefix, part))
			other := supportUser(t, db)
			otherToken, err := auth.GenerateUserJWT(cfg.JWTUserSecret, other, "")
			require.NoError(t, err)
			req, err = http.NewRequest("GET", server.URL+"/api/files/"+id, nil)
			require.NoError(t, err)
			req.AddCookie(&http.Cookie{Name: "user_token", Value: otherToken})
			req.Header.Set("Range", "bytes=0-511")
			response, err = server.Client().Do(req)
			require.NoError(t, err)
			response.Body.Close()
			require.Equal(t, 404, response.StatusCode)
			var count int
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM files").Scan(&count))
			require.Equal(t, 1, count)
			t.Logf("100 MiB upload (HDR=%t): %d stored bytes, authenticated range and stable replay verified", hdr, result.StoredSize)
		})
	}
}
