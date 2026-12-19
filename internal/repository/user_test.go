package repository

import (
	"context"
	"database/sql"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserRepo_GetByID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := &userRepo{db: db}
	userID := uuid.New()
	tariffID := uuid.New()

	t.Run("Успешное получение пользователя без полей баланса", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed FROM users WHERE id = $1")).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed",
			}).AddRow(userID, 1, 12345, "test@mail.ru", "testuser", "vpn_user", "http://sub", time.Now(), sql.NullTime{}, 0, true, 3, 0, tariffID, "tok", true, false))

		u, err := repo.GetByID(context.Background(), userID)
		assert.NoError(t, err)
		assert.NotNil(t, u)
		assert.Equal(t, userID, u.ID)
		assert.Equal(t, int64(12345), u.TelegramID.Int64)
		assert.Equal(t, 3, u.DevicesCount)
		assert.Equal(t, tariffID, u.TariffID.UUID)
		assert.False(t, u.OnboardingCompleted)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
