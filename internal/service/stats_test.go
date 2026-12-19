package service

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"remnawave-fusion/internal/repository"
)

func TestGetAdminStats(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := repository.New(db)
	statsSvc := NewStatsService(repo, nil)

	t.Run("Успешное извлечение и маппинг агрегированной статистики", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("WITH user_metrics AS")).
			WillReturnRows(sqlmock.NewRows([]string{
				"total_users", "active_users", "total_revenue",
				"u_day_curr", "u_day_diff", "r_day_curr", "r_day_diff",
				"u_month_curr", "u_month_diff", "r_month_curr", "r_month_diff",
				"u_half_curr", "u_half_diff", "r_half_curr", "r_half_diff",
				"u_year_curr", "u_year_diff", "r_year_curr", "r_year_diff",
			}).AddRow(
				1500, 850, 125000.0,
				12, 4, 3500.0, 500.0,
				240, 30, 45000.0, 5000.0,
				900, 120, 80000.0, 10000.0,
				1500, 200, 125000.0, 15000.0,
			))

		stats, err := statsSvc.GetAdminStats(context.Background())
		require.NoError(t, err)
		require.NotNil(t, stats)

		assert.Equal(t, 1500, stats.TotalUsers)
		assert.Equal(t, 850, stats.ActiveUsers)
		assert.Equal(t, 125000.0, stats.TotalRevenue)
		assert.Equal(t, 12, stats.Day.Users)
		assert.Equal(t, 4, stats.Day.UsersDiff)
		assert.Equal(t, 3500.0, stats.Day.Revenue)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
