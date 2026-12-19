package web

import (
	"encoding/json"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"testing"
)

func TestPublicGuidesNeverExposeDrafts(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	items := []repository.GuideArticle{{Slug: "happ-na-iphone", Title: "Happ на iPhone", Body: "PUBLIC BODY", Published: true}, {Slug: "private-draft", Title: "PRIVATE TITLE", Body: "PRIVATE SECRET", Published: false}}
	raw, err := json.Marshal(items)
	require.NoError(t, err)
	h := NewHandler(&config.Config{}, repository.New(db), nil, nil, nil, nil, nil, nil, nil)
	for _, slug := range []string{"", "happ-na-iphone", "private-draft", "not-found"} {
		mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).AddRow("guide_articles", string(raw)))
		req := httptest.NewRequest("GET", "/api/web/guides", nil)
		req.SetPathValue("slug", slug)
		rec := httptest.NewRecorder()
		h.HandleGuideArticles(rec, req)
		require.NotContains(t, rec.Body.String(), "PRIVATE")
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		if slug == "private-draft" || slug == "not-found" {
			require.Equal(t, 404, rec.Code)
		} else {
			require.Equal(t, 200, rec.Code)
		}
		if slug == "" {
			require.NotContains(t, rec.Body.String(), "PUBLIC BODY")
			require.Contains(t, rec.Body.String(), "happ-na-iphone")
		}
		if slug == "happ-na-iphone" {
			require.Contains(t, rec.Body.String(), "PUBLIC BODY")
		}
	}
	req := httptest.NewRequest("GET", "/api/web/guides/x", nil)
	req.SetPathValue("slug", "../x")
	rec := httptest.NewRecorder()
	h.HandleGuideArticles(rec, req)
	require.Equal(t, 404, rec.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}
