package service

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"remnawave-fusion/internal/repository"
)

func TestScheduleDeviceLimitDecrease(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := repository.New(db)
	pricing := NewPricingService(repo)
	deviceSvc := NewDeviceService(repo, pricing, nil)

	userID := uuid.New()
	tariffID := uuid.New()

	t.Run("Успешное планирование уменьшения лимита слотов со следующего периода", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed FROM users WHERE id = $1")).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed",
			}).AddRow(userID, 1, 1001, "test@mail.ru", "testuser", "vpn_user", "http://sub", time.Now(), time.Now().Add(15*24*time.Hour), 0, true, 4, 0, tariffID, "tok", true, true))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, name, description, price, duration_days, included_devices, extra_device_price, is_active, sort_order FROM tariffs WHERE id = $1")).
			WithArgs(tariffID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "price", "duration_days", "included_devices", "extra_device_price", "is_active", "sort_order"}).
				AddRow(tariffID, "Standard", "desc", 199.0, 30, 3, 50.0, true, 0))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT squad_id FROM tariff_squads WHERE tariff_id = $1")).
			WithArgs(tariffID).
			WillReturnRows(sqlmock.NewRows([]string{"squad_id"}))

		mock.ExpectExec(regexp.QuoteMeta("UPDATE users SET scheduled_device_limit = $1 WHERE id = $2")).
			WithArgs(3, userID).
			WillReturnResult(sqlmock.NewResult(1, 1))

		err := deviceSvc.ScheduleDeviceLimitDecrease(context.Background(), userID, 3)
		assert.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Отказ если целевой лимит не меньше текущего", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed FROM users WHERE id = $1")).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed",
			}).AddRow(userID, 1, 1001, "test@mail.ru", "testuser", "vpn_user", "http://sub", time.Now(), time.Now().Add(15*24*time.Hour), 0, true, 3, 0, tariffID, "tok", true, true))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, name, description, price, duration_days, included_devices, extra_device_price, is_active, sort_order FROM tariffs WHERE id = $1")).
			WithArgs(tariffID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "price", "duration_days", "included_devices", "extra_device_price", "is_active", "sort_order"}).
				AddRow(tariffID, "Standard", "desc", 199.0, 30, 3, 50.0, true, 0))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT squad_id FROM tariff_squads WHERE tariff_id = $1")).
			WithArgs(tariffID).
			WillReturnRows(sqlmock.NewRows([]string{"squad_id"}))

		err := deviceSvc.ScheduleDeviceLimitDecrease(context.Background(), userID, 3)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "целевой лимит должен быть меньше")
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
