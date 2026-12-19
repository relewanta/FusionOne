package repository

import (
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestGuideArticleValidation(t *testing.T) {
	good := GuideArticle{Slug: "happ-na-iphone", Title: "Happ на iPhone", Body: "## Установка\n\n1. Установите приложение.", Published: true}
	require.NoError(t, ValidateGuideArticles([]GuideArticle{good}))
	for _, slug := range []string{"../secret", "x/y", "javascript:alert", "UPPER", "-wrong", "wrong-", ""} {
		a := good
		a.Slug = slug
		require.Error(t, ValidateGuideArticles([]GuideArticle{a}))
	}
	require.Error(t, ValidateGuideArticles([]GuideArticle{good, good}))
	a := good
	a.Body = " "
	require.Error(t, ValidateGuideArticles([]GuideArticle{a}))
	a.Published = false
	require.NoError(t, ValidateGuideArticles([]GuideArticle{a}))
	a.Body = strings.Repeat("я", 30001)
	require.Error(t, ValidateGuideArticles([]GuideArticle{a}))
}
func TestGuideDefaultsBecomeIndependentAndCanStayEmpty(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := New(db)
	mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}))
	initial, err := LoadSettings(t.Context(), repo.Settings, nil)
	require.NoError(t, err)
	require.NotEmpty(t, initial.GuideArticles)
	require.NoError(t, ValidateGuideArticles(initial.GuideArticles))
	mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).AddRow("guide_articles", "[]"))
	empty, err := LoadSettings(t.Context(), repo.Settings, nil)
	require.NoError(t, err)
	require.Empty(t, empty.GuideArticles)
	require.NoError(t, mock.ExpectationsWereMet())
}
