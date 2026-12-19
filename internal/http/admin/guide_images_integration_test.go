package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/storage"
	"strings"
	"testing"
	"time"
)

func TestGuideImageUploadPreviewPublicationAndRetry(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	t.Chdir(t.TempDir())
	cfg := &config.Config{JWTAdminSecret: strings.Repeat("g", 40)}
	manager, err := storage.NewManager(cfg)
	require.NoError(t, err)
	services := &service.Services{GuideImages: service.NewGuideImagesService(repo, manager)}
	h := NewHandler(cfg, repo, services, nil, nil, nil)
	public := web.NewHandler(cfg, repo, services, nil, nil, nil, nil, manager, nil)
	createAdmin := func(role string) string {
		u := &repository.AdminUser{Login: uuid.NewString(), PasswordHash: "test-only", Role: role}
		require.NoError(t, repo.AdminUser.Create(ctx, u))
		u, err = repo.AdminUser.GetByLogin(ctx, u.Login)
		require.NoError(t, err)
		token, e := auth.GenerateJWT(cfg.JWTAdminSecret, u.ID, u.Login, "admin")
		require.NoError(t, e)
		return token
	}
	adminToken, moderatorToken := createAdmin("admin"), createAdmin("moderator")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/guide-images", middleware.RequireAdmin(cfg.JWTAdminSecret, h.Audited(h.HandleGuideImageUpload), repo.AdminUser))
	mux.HandleFunc("GET /api/admin/guide-images/{id}", middleware.RequireAdmin(cfg.JWTAdminSecret, h.HandleGuideImagePreview, repo.AdminUser))
	mux.HandleFunc("GET /api/web/guide-images/{id}", public.HandleGuideImage)
	server := httptest.NewServer(middleware.RequestTimeouts(time.Second)(middleware.AdminRequestSafety(cfg)(mux)))
	defer server.Close()
	upload := func(data []byte, id, token, origin string) *http.Response {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, e := writer.CreateFormFile("file", "screen.jpg")
		require.NoError(t, e)
		_, e = part.Write(data)
		require.NoError(t, e)
		require.NoError(t, writer.Close())
		req, e := http.NewRequest("POST", server.URL+"/api/admin/guide-images", &body)
		require.NoError(t, e)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req.Header.Set("Idempotency-Key", id)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, e := server.Client().Do(req)
		require.NoError(t, e)
		return res
	}
	src := image.NewRGBA(image.Rect(0, 0, 640, 420))
	for y := 0; y < 420; y++ {
		for x := 0; x < 640; x++ {
			src.Set(x, y, color.RGBA{R: byte(x), G: byte(y), B: 88, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, src, &jpeg.Options{Quality: 100}))
	original := append(buf.Bytes(), []byte("PRIVATE-GPS-METADATA")...)
	id := uuid.NewString()
	for _, check := range []struct {
		token, origin string
		want          int
	}{{"", "", 401}, {moderatorToken, "", 403}, {adminToken, "https://evil.test", 403}} {
		res := upload(original, uuid.NewString(), check.token, check.origin)
		require.Equal(t, check.want, res.StatusCode)
		res.Body.Close()
	}
	res := upload(original, id, adminToken, server.URL)
	body, e := io.ReadAll(res.Body)
	res.Body.Close()
	require.NoError(t, e)
	require.Equal(t, 200, res.StatusCode, string(body))
	var receipt struct {
		Image repository.GuideImage `json:"image"`
		URL   string                `json:"url"`
	}
	require.NoError(t, json.Unmarshal(body, &receipt))
	require.Equal(t, "/api/web/guide-images/"+id, receipt.URL)
	for i := 0; i < 2; i++ {
		res = upload(original, id, adminToken, "")
		require.Equal(t, 200, res.StatusCode)
		res.Body.Close()
	}
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM guide_images`).Scan(&count))
	require.Equal(t, 1, count, "stable retry stores one image")
	res = upload(append(original, 1), id, adminToken, "")
	require.Equal(t, 409, res.StatusCode)
	res.Body.Close()
	get := func(path, token string, header http.Header) *http.Response {
		req, e := http.NewRequest("GET", server.URL+path, nil)
		require.NoError(t, e)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		}
		if header != nil {
			req.Header = header
		}
		response, e := server.Client().Do(req)
		require.NoError(t, e)
		return response
	}
	res = get(receipt.URL, "", nil)
	require.Equal(t, 404, res.StatusCode)
	res.Body.Close()
	preview := "/api/admin/guide-images/" + id
	res = get(preview, "", nil)
	require.Equal(t, 401, res.StatusCode)
	res.Body.Close()
	res = get(preview, moderatorToken, nil)
	require.Equal(t, 403, res.StatusCode)
	res.Body.Close()
	res = get(preview, adminToken, nil)
	saved, e := io.ReadAll(res.Body)
	res.Body.Close()
	require.NoError(t, e)
	require.Equal(t, 200, res.StatusCode)
	require.Equal(t, "image/jpeg", res.Header.Get("Content-Type"))
	require.NotContains(t, string(saved), "PRIVATE-GPS")
	require.Less(t, len(saved), len(original))
	require.Equal(t, int64(len(saved)), receipt.Image.Size)
	articles := []repository.GuideArticle{{Slug: "setup", Title: "Настройка", Body: "![Скриншот](" + receipt.URL + " =640x420)", Published: false}}
	publish := func(value bool) {
		articles[0].Published = value
		raw, e := json.Marshal(articles)
		require.NoError(t, e)
		require.NoError(t, repo.Settings.Set(ctx, "guide_articles", string(raw)))
	}
	publish(false)
	res = get(receipt.URL, "", nil)
	require.Equal(t, 404, res.StatusCode)
	res.Body.Close()
	publish(true)
	res = get(receipt.URL, "", nil)
	data, e := io.ReadAll(res.Body)
	res.Body.Close()
	require.NoError(t, e)
	require.Equal(t, saved, data)
	require.Contains(t, res.Header.Get("Cache-Control"), "no-store")
	res = get(receipt.URL, "", http.Header{"Range": []string{"bytes=0-9"}})
	partial, e := io.ReadAll(res.Body)
	res.Body.Close()
	require.NoError(t, e)
	require.Equal(t, 206, res.StatusCode)
	require.Equal(t, saved[:10], partial)
	publish(false)
	res = get(receipt.URL, "", nil)
	require.Equal(t, 404, res.StatusCode)
	res.Body.Close()
	res = upload([]byte("<svg onload=alert(1)></svg>"), uuid.NewString(), adminToken, "")
	require.Equal(t, 400, res.StatusCode)
	res.Body.Close()
	// PNG alpha survives re-encoding; it is stored in the separate guide namespace.
	pngSrc := image.NewNRGBA(image.Rect(0, 0, 80, 100))
	pngSrc.SetNRGBA(5, 6, color.NRGBA{R: 200, A: 81})
	buf.Reset()
	require.NoError(t, png.Encode(&buf, pngSrc))
	res = upload(buf.Bytes(), uuid.NewString(), adminToken, "")
	require.Equal(t, 200, res.StatusCode)
	res.Body.Close()
	res = upload(make([]byte, service.GuideImageInputLimit+1), uuid.NewString(), adminToken, "")
	require.Equal(t, 413, res.StatusCode)
	res.Body.Close()
	assertGuideUploadAbortsReleaseGate(t, server, adminToken, true)
	slowServer := httptest.NewServer(middleware.Timeout(25 * time.Millisecond)(middleware.AdminRequestSafety(cfg)(mux)))
	assertGuideUploadAbortsReleaseGate(t, slowServer, adminToken, false)
	slowServer.Close()
	var storedCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM guide_images`).Scan(&storedCount))
	require.Equal(t, 2, storedCount)
	countDisk := func() int {
		count := 0
		require.NoError(t, filepath.WalkDir("data/uploads/guide-images", func(_ string, item fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !item.IsDir() {
				count++
			}
			return nil
		}))
		return count
	}
	require.Equal(t, 2, countDisk())
	_, err = db.Exec(`INSERT INTO guide_images(id,request_hash,storage_backend,storage_key,mime_type,size,original_size,width,height) SELECT gen_random_uuid(),repeat('a',64),'local','quota-test/'||i,'image/jpeg',20971520,1,1,1 FROM generate_series(1,26) i`)
	require.NoError(t, err)
	res = upload(original, uuid.NewString(), adminToken, "")
	quotaBody, e := io.ReadAll(res.Body)
	res.Body.Close()
	require.NoError(t, e)
	require.Equal(t, 409, res.StatusCode, string(quotaBody))
	require.Contains(t, string(quotaBody), "512")
	require.Equal(t, 2, countDisk(), "quota failure removes the uncommitted stored object")
	var supportCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&supportCount))
	require.Zero(t, supportCount)
	t.Logf("stored JPG %d -> %d bytes, private preview, public publish/unpublish and Range passed", len(original), len(saved))
}

func assertGuideUploadAbortsReleaseGate(t *testing.T, server *httptest.Server, token string, cancelRequest bool) {
	t.Helper()
	reader, writer := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/admin/guide-images", reader)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=unfinished")
	req.Header.Set("Idempotency-Key", uuid.NewString())
	req.Header.Set("Origin", server.URL)
	req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
	type result struct {
		status int
		err    error
	}
	done := make(chan result, 1)
	go func() {
		response, callErr := server.Client().Do(req)
		if response != nil {
			response.Body.Close()
			done <- result{status: response.StatusCode}
			return
		}
		done <- result{err: callErr}
	}()
	deadline := time.Now().Add(time.Second)
	for len(guideImageUploads) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	require.NotEmpty(t, guideImageUploads, "request body should hold one bounded upload slot")
	if cancelRequest {
		cancel()
	} else {
		time.Sleep(75 * time.Millisecond)
	}
	_ = writer.Close()
	select {
	case got := <-done:
		if cancelRequest {
			require.Error(t, got.err)
		} else {
			require.Equal(t, http.StatusServiceUnavailable, got.status)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled or timed out upload did not return")
	}
	require.Eventually(t, func() bool { return len(guideImageUploads) == 0 }, time.Second, 5*time.Millisecond,
		"cancelled or timed out request must release its upload slot")
}
