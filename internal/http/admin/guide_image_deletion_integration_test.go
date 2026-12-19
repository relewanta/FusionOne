package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/storage"
)

func TestGuideImageDeletionLifecycleAndRecovery(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	// Production canonical schema makes each append-only audit event use a
	// unique operation ID. Exercise that invariant here; the legacy migration
	// fixture does not otherwise install this canonical constraint.
	_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_operation_id_key UNIQUE(operation_id)`)
	require.NoError(t, err)
	t.Chdir(t.TempDir())
	cfg := &config.Config{JWTAdminSecret: strings.Repeat("d", 40)}
	manager, err := storage.NewManager(cfg)
	require.NoError(t, err)
	svc := service.NewGuideImagesService(repo, manager)
	h := NewHandler(cfg, repo, &service.Services{GuideImages: svc}, nil, nil, nil)
	createAdmin := func(role string) (int, string) {
		user := &repository.AdminUser{Login: uuid.NewString(), PasswordHash: "test-only", Role: role}
		require.NoError(t, repo.AdminUser.Create(ctx, user))
		user, err = repo.AdminUser.GetByLogin(ctx, user.Login)
		require.NoError(t, err)
		token, e := auth.GenerateJWT(cfg.JWTAdminSecret, user.ID, user.Login, "admin")
		require.NoError(t, e)
		return user.ID, token
	}
	adminID, adminToken := createAdmin("admin")
	_, moderatorToken := createAdmin("moderator")
	mux := http.NewServeMux()
	owner := func(fn http.HandlerFunc) http.HandlerFunc {
		return middleware.RequireAdmin(cfg.JWTAdminSecret, fn, repo.AdminUser)
	}
	mux.HandleFunc("GET /api/admin/guide-images", owner(h.HandleGuideImagesList))
	mux.HandleFunc("DELETE /api/admin/guide-images/{id}", owner(h.Audited(h.HandleGuideImageDelete)))
	mux.HandleFunc("GET /api/admin/guide-images/{id}", owner(h.HandleGuideImagePreview))
	mux.HandleFunc("POST /api/admin/settings_save", owner(h.HandleWebAdminSettingsSave))
	server := httptest.NewServer(middleware.AdminRequestSafety(cfg)(mux))
	defer server.Close()
	deleteTokens := map[string]string{}
	request := func(method, path, token, origin string, body []byte) (int, []byte) {
		req, e := http.NewRequest(method, server.URL+path, bytes.NewReader(body))
		require.NoError(t, e)
		if method == "DELETE" {
			req.Header.Set("If-Match", deleteTokens[path])
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if len(body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		res, e := server.Client().Do(req)
		require.NoError(t, e)
		defer res.Body.Close()
		data, e := io.ReadAll(res.Body)
		require.NoError(t, e)
		return res.StatusCode, data
	}
	var encoded bytes.Buffer
	require.NoError(t, png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, 50, 60))))
	asset, err := svc.Upload(ctx, uuid.NewString(), adminID, encoded.Bytes())
	require.NoError(t, err)
	disk := filepath.Join("data/uploads", asset.Key)
	supportKey := "support-unrelated.jpg"
	_, err = manager.UploadFile(ctx, "local", supportKey, strings.NewReader("support attachment"), 18, "image/jpeg")
	require.NoError(t, err)
	list := func() struct {
		Images []repository.GuideImageItem `json:"images"`
		Bytes  int64                       `json:"bytes"`
	} {
		code, data := request("GET", "/api/admin/guide-images", adminToken, "", nil)
		require.Equal(t, 200, code, string(data))
		var result struct {
			Images []repository.GuideImageItem `json:"images"`
			Bytes  int64                       `json:"bytes"`
		}
		require.NoError(t, json.Unmarshal(data, &result))
		for _, image := range result.Images {
			deleteTokens["/api/admin/guide-images/"+image.ID] = image.Revision
		}
		return result
	}
	setArticles := func(articles []repository.GuideArticle) {
		raw, e := json.Marshal(articles)
		require.NoError(t, e)
		require.NoError(t, repo.Settings.Set(ctx, "guide_articles", string(raw)))
	}
	remove := func(id string) (int, []byte) {
		list() // Explicitly refresh pending-deletion snapshots; absent assets retain stale token.
		return request("DELETE", "/api/admin/guide-images/"+id, adminToken, server.URL, nil)
	}
	for _, method := range []string{"GET", "DELETE"} {
		path := "/api/admin/guide-images"
		if method == "DELETE" {
			path += "/" + asset.ID
		}
		code, _ := request(method, path, "", "", nil)
		require.Equal(t, 401, code)
		code, _ = request(method, path, moderatorToken, "", nil)
		require.Equal(t, 403, code)
	}
	code, _ := request("DELETE", "/api/admin/guide-images/"+asset.ID, adminToken, "https://evil.test", nil)
	require.Equal(t, 403, code)
	missingCode, _ := request("DELETE", "/api/admin/guide-images/"+asset.ID, adminToken, server.URL, nil)
	require.Equal(t, 428, missingCode)
	article := repository.GuideArticle{Slug: "setup", Title: "Установка", Body: "![Картинка](" + asset.URL() + ")", Published: false}
	setArticles([]repository.GuideArticle{article})
	require.Len(t, list().Images[0].UsedIn, 1)
	code, _ = remove(asset.ID)
	require.Equal(t, 409, code, "saved drafts are protected")
	article.Published = true
	setArticles([]repository.GuideArticle{article})
	code, _ = remove(asset.ID)
	require.Equal(t, 409, code, "published references are protected")
	_, err = os.Stat(disk)
	require.NoError(t, err)
	setArticles([]repository.GuideArticle{})
	code, data := remove(asset.ID)
	require.Equal(t, 200, code, string(data))
	_, err = os.Stat(disk)
	require.True(t, os.IsNotExist(err), "actual stored file is removed")
	require.Empty(t, list().Images)
	require.Zero(t, list().Bytes)
	record, err := repo.GetGuideImage(ctx, asset.ID)
	require.NoError(t, err)
	require.True(t, record.PurgedAt.Valid)
	code, _ = remove(asset.ID)
	require.Equal(t, 409, code, "stale retry does not mutate; fresh list already confirms absence")
	_, err = svc.Upload(ctx, asset.ID, adminID, encoded.Bytes())
	require.ErrorIs(t, err, repository.ErrGuideImageUnavailable, "old upload retries cannot resurrect the image")
	code, _ = request("GET", "/api/admin/guide-images/"+asset.ID, adminToken, "", nil)
	require.Equal(t, 404, code)
	stale := repository.AppSettings{TrialDays: 3, TrialDevices: 3, LegalRevision: "1", AppName: "Калитка VPN", VpnApps: repository.DefaultVPNApps(nil), SupportChannel: "web", StorageBackend: "local", GuideArticles: []repository.GuideArticle{article}}
	currentSettings, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	settingsRevision := nativeOwnerRevision(t, h, ctx, "settings", "singleton", settingsRecord(currentSettings).Revision)
	payload := struct {
		repository.AppSettings
		ExpectedRevision string `json:"expected_revision"`
	}{stale, settingsRevision}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	code, data = request("POST", "/api/admin/settings_save", adminToken, server.URL, raw)
	require.Equal(t, 409, code, string(data))
	require.Contains(t, string(data), "изображение")
	// A storage failure must remain in the library and count towards the quota.
	second, err := svc.Upload(ctx, uuid.NewString(), adminID, encoded.Bytes())
	require.NoError(t, err)
	directory := filepath.Dir(filepath.Join("data/uploads", second.Key))
	t.Cleanup(func() { _ = os.Chmod(directory, 0700) })
	err = os.Chmod(directory, 0500)
	require.NoError(t, err)
	code, _ = remove(second.ID)
	require.Equal(t, 503, code)
	result := list()
	require.Len(t, result.Images, 1)
	require.True(t, result.Images[0].Deleting)
	require.Equal(t, second.Size, result.Bytes)
	stale.GuideArticles[0].Body = "![Картинка](" + second.URL() + ")"
	payload.AppSettings = stale
	raw, err = json.Marshal(payload)
	require.NoError(t, err)
	code, data = request("POST", "/api/admin/settings_save", adminToken, server.URL, raw)
	require.Equal(t, 409, code, string(data), "pending deletion cannot acquire new article references")
	_, err = os.Stat(filepath.Join("data/uploads", second.Key))
	require.NoError(t, err)
	err = os.Chmod(directory, 0700)
	require.NoError(t, err)
	code, data = remove(second.ID)
	require.Equal(t, 200, code, string(data))
	require.Empty(t, list().Images)
	// Even when metadata confirmation fails after disk deletion, a retry completes it.
	third, err := svc.Upload(ctx, uuid.NewString(), adminID, encoded.Bytes())
	require.NoError(t, err)
	_, err = db.Exec(`CREATE FUNCTION fail_guide_purge() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.purged_at IS NOT NULL THEN RAISE EXCEPTION 'test lost purge confirmation'; END IF; RETURN NEW; END $$; CREATE TRIGGER fail_purge BEFORE UPDATE ON guide_images FOR EACH ROW EXECUTE FUNCTION fail_guide_purge()`)
	require.NoError(t, err)
	code, _ = remove(third.ID)
	require.Equal(t, 503, code)
	_, err = os.Stat(filepath.Join("data/uploads", third.Key))
	require.True(t, os.IsNotExist(err))
	require.True(t, list().Images[0].Deleting)
	_, err = db.Exec(`DROP TRIGGER fail_purge ON guide_images`)
	require.NoError(t, err)
	code, _ = remove(third.ID)
	require.Equal(t, 200, code)
	require.Empty(t, list().Images)
	require.FileExists(t, filepath.Join("data/uploads", supportKey), "support files are not part of the library")
	t.Log("disk purge, quota release, used draft/published protection, auth/CSRF, stale save/upload denial, storage failure and lost confirmation recovery passed")
}

func TestGuideImageDeleteSerializesWithArticleSave(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := context.Background()
	t.Chdir(t.TempDir())
	manager, err := storage.NewManager(&config.Config{})
	require.NoError(t, err)
	var encoded bytes.Buffer
	require.NoError(t, png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	user := &repository.AdminUser{Login: uuid.NewString(), PasswordHash: "test", Role: "admin"}
	require.NoError(t, repo.AdminUser.Create(ctx, user))
	user, err = repo.AdminUser.GetByLogin(ctx, user.Login)
	require.NoError(t, err)
	svc := service.NewGuideImagesService(repo, manager)
	asset, err := svc.Upload(ctx, uuid.NewString(), user.ID, encoded.Bytes())
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.Exec(`SELECT pg_advisory_xact_lock(821379104)`)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- svc.Delete(ctx, asset.ID) }()
	select {
	case err := <-done:
		t.Fatalf("delete escaped settings lock: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	raw, err := json.Marshal([]repository.GuideArticle{{Slug: "setup", Title: "Настройка", Body: "![Скриншот](" + asset.URL() + ")"}})
	require.NoError(t, err)
	_, err = tx.Exec(`INSERT INTO settings(key,value) VALUES('guide_articles',$1)`, string(raw))
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	select {
	case err := <-done:
		require.ErrorIs(t, err, repository.ErrGuideImageInUse)
	case <-time.After(3 * time.Second):
		t.Fatal("delete did not resume")
	}
	require.FileExists(t, filepath.Join("data/uploads", asset.Key))
}
