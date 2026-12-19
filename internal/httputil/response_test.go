package httputil

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRespondJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	payload := map[string]string{"status": "ok", "role": "admin"}

	RespondJSON(rec, http.StatusOK, payload)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))

	var res map[string]string
	err := json.Unmarshal(rec.Body.Bytes(), &res)
	require.NoError(t, err)
	assert.Equal(t, "ok", res["status"])
	assert.Equal(t, "admin", res["role"])
}

func TestRespondError(t *testing.T) {
	rec := httptest.NewRecorder()
	RespondError(rec, http.StatusForbidden, "Доступ запрещен")

	assert.Equal(t, http.StatusForbidden, rec.Code)

	var res ErrorResponse
	err := json.Unmarshal(rec.Body.Bytes(), &res)
	require.NoError(t, err)
	assert.Equal(t, "Доступ запрещен", res.Error)
}

func TestDecodeJSON(t *testing.T) {
	type Sample struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}

	t.Run("Успешный парсинг валидного JSON", func(t *testing.T) {
		body := `{"name":"test","count":10}`
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		rec := httptest.NewRecorder()

		var dst Sample
		err := DecodeJSON(req, rec, &dst, 1024)
		assert.NoError(t, err)
		assert.Equal(t, "test", dst.Name)
		assert.Equal(t, 10, dst.Count)
	})

	t.Run("Ошибка при превышении размера тела", func(t *testing.T) {
		body := `{"name":"large_payload_exceeding_limit","count":10}`
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		rec := httptest.NewRecorder()

		var dst Sample
		err := DecodeJSON(req, rec, &dst, 10) // лимит 10 байт
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "превышает лимит")
	})

	t.Run("Ошибка при синтаксически неверном JSON", func(t *testing.T) {
		body := `{"name":"test", count:}`
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		rec := httptest.NewRecorder()

		var dst Sample
		err := DecodeJSON(req, rec, &dst, 1024)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "некорректный JSON")
	})

	t.Run("Ошибка при пустом теле запроса", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/", strings.NewReader(""))
		rec := httptest.NewRecorder()

		var dst Sample
		err := DecodeJSON(req, rec, &dst, 1024)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "не может быть пустым")
	})
}
