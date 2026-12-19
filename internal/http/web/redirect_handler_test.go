package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

func setupRedirectTestEnv(t *testing.T) (*Handler, sqlmock.Sqlmock) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)

	cfg := &config.Config{
		SubBaseURL: "https://sub.domain.com",
	}

	repo := repository.New(db)
	h := &Handler{
		cfg:  cfg,
		repo: repo,
	}
	return h, mock
}

func TestHandleAppRedirect(t *testing.T) {
	t.Run("Успешный редирект для happ приложения", func(t *testing.T) {
		h, mock := setupRedirectTestEnv(t)

		mock.ExpectQuery(regexp.QuoteMeta("SELECT key, value FROM settings")).
			WillReturnRows(sqlmock.NewRows([]string{"key", "value"}))

		target := "https://sub.domain.com/token123"
		req := httptest.NewRequest("GET", "/api/redirect?app=happ&url="+url.QueryEscape(target), nil)
		rec := httptest.NewRecorder()

		h.HandleAppRedirect(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), "happ://add/https://sub.domain.com/token123")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Успешный редирект для incy приложения", func(t *testing.T) {
		h, mock := setupRedirectTestEnv(t)

		mock.ExpectQuery(regexp.QuoteMeta("SELECT key, value FROM settings")).
			WillReturnRows(sqlmock.NewRows([]string{"key", "value"}))

		target := "https://sub.domain.com/token123"
		req := httptest.NewRequest("GET", "/api/redirect?app=incy&url="+url.QueryEscape(target), nil)
		rec := httptest.NewRecorder()

		h.HandleAppRedirect(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), "incy://add/https://sub.domain.com/token123")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Запрет вредоносных схем (javascript: или file://)", func(t *testing.T) {
		h, _ := setupRedirectTestEnv(t)

		target := "javascript:alert(1)"
		req := httptest.NewRequest("GET", "/api/redirect?app=happ&url="+url.QueryEscape(target), nil)
		rec := httptest.NewRecorder()

		h.HandleAppRedirect(rec, req)

		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("Запрет неизвестного приложения", func(t *testing.T) {
		h, mock := setupRedirectTestEnv(t)

		mock.ExpectQuery(regexp.QuoteMeta("SELECT key, value FROM settings")).
			WillReturnRows(sqlmock.NewRows([]string{"key", "value"}))

		target := "https://sub.domain.com/token123"
		req := httptest.NewRequest("GET", "/api/redirect?app=unknown_app&url="+url.QueryEscape(target), nil)
		rec := httptest.NewRecorder()

		h.HandleAppRedirect(rec, req)

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
