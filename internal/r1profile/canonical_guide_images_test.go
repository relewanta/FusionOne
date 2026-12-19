package r1profile

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestCanonicalGuideImagesUseCanonicalAdminSessionAndOwnerPolicy(t *testing.T) {
	t.Chdir(t.TempDir())
	f := newCanonicalAuthFixture(t)

	login := func(name, role string) *http.Cookie {
		hash, err := bcrypt.GenerateFromPassword([]byte("guide-fixture-pass"), bcrypt.MinCost)
		require.NoError(t, err)
		var id int
		require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES($1,$2,$3) RETURNING id`, name, string(hash), role).Scan(&id))
		return supportExistingStaffSecurityFixture(t, f, id, name, "guide-fixture-pass")
	}
	adminCookie := login("guide-owner", "admin")
	moderatorCookie := login("guide-moderator", "moderator")

	var pngData bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.Set(x, y, color.RGBA{R: 30, G: 80, B: 160, A: 255})
		}
	}
	require.NoError(t, png.Encode(&pngData, img))
	key := uuid.NewString()
	request := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		file, err := form.CreateFormFile("file", "guide.png")
		require.NoError(t, err)
		_, err = file.Write(pngData.Bytes())
		require.NoError(t, err)
		require.NoError(t, form.Close())
		req := httptest.NewRequest(http.MethodPost, "/api/admin/guide-images", &body)
		req.Host = "admin.example.test"
		req.RemoteAddr = "fixture-" + uuid.NewString() + ":1234"
		req.Header.Set("Origin", "https://admin.example.test")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Idempotency-Key", key)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		f.startup.handler().ServeHTTP(w, req)
		return w
	}
	require.Equal(t, http.StatusUnauthorized, request(nil).Code)
	require.Equal(t, http.StatusForbidden, request(moderatorCookie).Code)

	upload := request(adminCookie)
	require.Equal(t, http.StatusOK, upload.Code, upload.Body.String())
	var receipt struct {
		Image struct {
			ID string `json:"id"`
		} `json:"image"`
	}
	require.NoError(t, json.Unmarshal(upload.Body.Bytes(), &receipt))
	require.NotEmpty(t, receipt.Image.ID)

	list := f.request(http.MethodGet, "/api/admin/guide-images", "", adminCookie)
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	require.Contains(t, list.Body.String(), receipt.Image.ID)
	preview := f.request(http.MethodGet, "/api/admin/guide-images/"+receipt.Image.ID, "", adminCookie)
	require.Equal(t, http.StatusOK, preview.Code)
	require.Equal(t, "image/png", preview.Header().Get("Content-Type"))
}
