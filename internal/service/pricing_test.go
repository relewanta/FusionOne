package service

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

	"remnawave-fusion/internal/repository"
)

func TestCalculateRenewalPrice(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := repository.New(db)
	pricingService := NewPricingService(repo)

	userID := uuid.New()
	tariffID := uuid.New()

	tariff := &repository.Tariff{
		ID:               tariffID,
		Name:             "Standard",
		Price:            199.0,
		DurationDays:     30,
		IncludedDevices:  3,
		ExtraDevicePrice: 50.0,
		IsActive:         true,
	}

	t.Run("Базовое продление (3 устройства, без скидок)", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed FROM users WHERE id = $1")).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed",
			}).AddRow(userID, 1, 12345, "test@mail.ru", "user", "vpn", "sub", time.Now(), sql.NullTime{}, 0, true, 3, 0, tariffID, "", true, true))

		price, devCount, err := pricingService.CalculateRenewalPrice(context.Background(), userID, tariff)
		require.NoError(t, err)
		assert.Equal(t, 199.0, price)
		assert.Equal(t, 3, devCount)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Продление с 4 устройствами (1 доп. слот = +50 руб.)", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed FROM users WHERE id = $1")).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed",
			}).AddRow(userID, 1, 12345, "test@mail.ru", "user", "vpn", "sub", time.Now(), sql.NullTime{}, 0, true, 4, 0, tariffID, "", true, true))

		price, devCount, err := pricingService.CalculateRenewalPrice(context.Background(), userID, tariff)
		require.NoError(t, err)
		assert.Equal(t, 249.0, price)
		assert.Equal(t, 4, devCount)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Продление со скидкой 20%", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed FROM users WHERE id = $1")).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed",
			}).AddRow(userID, 1, 12345, "test@mail.ru", "user", "vpn", "sub", time.Now(), sql.NullTime{}, 20, true, 3, 0, tariffID, "", true, true))
		mock.ExpectQuery("SELECT COALESCE\\(active_discount,0\\)").WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{"percent", "id", "tariffs", "code", "reserved"}).AddRow(20, uuid.New(), "{}", "DISCOUNT20", false))

		price, devCount, err := pricingService.CalculateRenewalPrice(context.Background(), userID, tariff)
		require.NoError(t, err)
		assert.InDelta(t, 159.2, price, 0.01)
		assert.Equal(t, 3, devCount)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestCalculateDeviceAddPrice(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := repository.New(db)
	pricingService := NewPricingService(repo)

	userID := uuid.New()
	tariffID := uuid.New()

	t.Run("Расчет стоимости доп. слота на 15 оставшихся дней", func(t *testing.T) {
		exp := time.Now().UTC().Add(15 * 24 * time.Hour)

		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed FROM users WHERE id = $1")).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed",
			}).AddRow(userID, 1, 12345, "test@mail.ru", "user", "vpn", "sub", time.Now(), exp, 0, true, 3, 0, tariffID, "", true, true))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, name, description, price, duration_days, included_devices, extra_device_price, is_active, sort_order FROM tariffs WHERE id = $1")).
			WithArgs(tariffID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "price", "duration_days", "included_devices", "extra_device_price", "is_active", "sort_order"}).
				AddRow(tariffID, "Standard", "desc", 199.0, 30, 3, 50.0, true, 0))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT squad_id FROM tariff_squads WHERE tariff_id = $1")).
			WithArgs(tariffID).
			WillReturnRows(sqlmock.NewRows([]string{"squad_id"}))

		price, err := pricingService.CalculateDeviceAddPrice(context.Background(), userID)
		require.NoError(t, err)
		assert.Equal(t, 25.0, price)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
