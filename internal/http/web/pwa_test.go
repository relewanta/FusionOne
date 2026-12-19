package web

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/repository"
)

func TestPWAManifestsAreSeparateBrandedAndScoped(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("SELECT value FROM settings WHERE key = \\$1").WithArgs("app_name").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow("Калитка Тест"))
	mock.ExpectQuery("SELECT value FROM settings WHERE key = \\$1").WithArgs("app_logo").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow("not-a-secret-logo-token"))
	h := NewHandler(nil, repository.New(db), nil, nil, nil, nil, nil, nil, nil)

	user := httptest.NewRecorder()
	h.HandlePWAManifest(user, httptest.NewRequest("GET", "/api/web/pwa/manifest?app=account&theme=light", nil))
	require.Equal(t, 200, user.Code)
	require.Equal(t, "no-cache, must-revalidate", user.Header().Get("Cache-Control"))
	var userManifest pwaManifest
	require.NoError(t, json.Unmarshal(user.Body.Bytes(), &userManifest))
	require.Equal(t, "Калитка Тест", userManifest.Name)
	require.Equal(t, "/dashboard", userManifest.ID)
	require.Equal(t, "/dashboard?section=overview", userManifest.StartURL)
	require.Equal(t, "/dashboard", userManifest.Scope)
	require.Equal(t, "standalone", userManifest.Display)
	require.Equal(t, "#f6f7fb", userManifest.ThemeColor)
	require.Len(t, userManifest.Icons, 4)
	require.NotContains(t, user.Body.String(), "not-a-secret-logo-token")
	require.NoError(t, mock.ExpectationsWereMet())

	admin := httptest.NewRecorder()
	h.HandlePWAManifest(admin, httptest.NewRequest("GET", "/api/web/pwa/manifest?app=admin&theme=dark", nil))
	require.Equal(t, 200, admin.Code)
	var adminManifest pwaManifest
	require.NoError(t, json.Unmarshal(admin.Body.Bytes(), &adminManifest))
	require.NotEqual(t, userManifest.ID, adminManifest.ID)
	require.NotEqual(t, userManifest.Scope, adminManifest.Scope)
	require.NotEqual(t, userManifest.StartURL, adminManifest.StartURL)
	require.NotEqual(t, userManifest.Name, adminManifest.Name)
	require.Equal(t, "#111522", adminManifest.BackgroundColor)
}

func TestPWAIconsAreSizedBrandedAndDoNotExposeStoredLogo(t *testing.T) {
	logo := image.NewNRGBA(image.Rect(0, 0, 20, 12))
	for y := 0; y < logo.Bounds().Dy(); y++ {
		for x := 0; x < logo.Bounds().Dx(); x++ {
			logo.SetNRGBA(x, y, color.NRGBA{R: 230, G: 40, B: 70, A: 255})
		}
	}
	var encoded bytes.Buffer
	require.NoError(t, png.Encode(&encoded, logo))
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery("SELECT value FROM settings WHERE key = \\$1").WithArgs("app_logo").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(base64.StdEncoding.EncodeToString(encoded.Bytes())))
	h := NewHandler(nil, repository.New(db), nil, nil, nil, nil, nil, nil, nil)
	w := httptest.NewRecorder()
	h.HandlePWAIcon(w, httptest.NewRequest("GET", "/api/web/pwa/icon?app=account&size=192&purpose=maskable", nil))
	require.Equal(t, 200, w.Code)
	require.Equal(t, "image/png", w.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	require.NotContains(t, w.Body.String(), base64.StdEncoding.EncodeToString(encoded.Bytes()))
	img, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 192, 192), img.Bounds())
	background := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
	require.Equal(t, color.NRGBA{R: 9, G: 9, B: 11, A: 255}, background)
	center := color.NRGBAModel.Convert(img.At(96, 96)).(color.NRGBA)
	require.Greater(t, center.R, center.B)
	require.NoError(t, mock.ExpectationsWereMet())

	admin := httptest.NewRecorder()
	h.HandlePWAIcon(admin, httptest.NewRequest("GET", "/api/web/pwa/icon?app=admin&size=512&purpose=maskable", nil))
	require.Equal(t, 200, admin.Code)
	adminImage, err := png.Decode(bytes.NewReader(admin.Body.Bytes()))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 512, 512), adminImage.Bounds())
	require.NotEqual(t, center, color.NRGBAModel.Convert(adminImage.At(256, 256)).(color.NRGBA))
}

func TestPWARejectsUnknownAppAndUnsupportedIconSizes(t *testing.T) {
	h := &Handler{}
	manifest := httptest.NewRecorder()
	h.HandlePWAManifest(manifest, httptest.NewRequest("GET", "/api/web/pwa/manifest?app=other", nil))
	require.Equal(t, 400, manifest.Code)
	icon := httptest.NewRecorder()
	h.HandlePWAIcon(icon, httptest.NewRequest("GET", "/api/web/pwa/icon?app=account&size=1024", nil))
	require.Equal(t, 400, icon.Code)
	longName := strings.Repeat("A", 24)
	require.Equal(t, 16, len([]rune(shortPWAName(longName))))
}
