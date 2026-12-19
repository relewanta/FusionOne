package service

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"remnawave-fusion/internal/testutil"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
)

func setupBillingTestEnv(t *testing.T) (*repository.Repository, *BillingService, sqlmock.Sqlmock) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)

	repo := repository.New(db)
	pricing := NewPricingService(repo)
	vpn := &integrationVPN{}
	billing := NewBillingService(repo, vpn, pricing)

	return repo, billing, mock
}

func TestCreateSubscriptionInvoice(t *testing.T) {
	_, billing, mock := setupBillingTestEnv(t)
	payManager := payment.NewManager()
	payManager.Register(testutil.NewPendingProvider())
	payManager.SetDefault("test")

	userID := uuid.New()
	tariffID := uuid.New()

	t.Run("Успешное создание инвойса", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, name, description, price, duration_days, included_devices, extra_device_price, is_active, sort_order FROM tariffs WHERE id = $1")).
			WithArgs(tariffID).WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "price", "duration_days", "included_devices", "extra_device_price", "is_active", "sort_order"}).
			AddRow(tariffID, "Standard", "desc", 199.0, 30, 3, 50.0, true, 0))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT squad_id FROM tariff_squads")).WithArgs(tariffID).WillReturnRows(sqlmock.NewRows([]string{"squad_id"}))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, serial_id")).WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{
			"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed",
		}).AddRow(userID, 1, 12345, "test@mail.ru", "user", "vpn", "sub", time.Now(), sql.NullTime{}, 0, true, 3, 0, tariffID, "", true, true))

		mock.ExpectQuery("INSERT INTO operation_leases").WithArgs("checkout:"+userID.String(), sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"claimed"}).AddRow(1))
		mock.ExpectQuery("SELECT c.id,c.target").WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{"id", "target", "amount", "transaction_id", "pay_url", "state"}))
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT COALESCE\\(active_discount,0\\)").WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{"percent", "id", "tariffs", "code", "reserved"}).AddRow(0, nil, "{}", "", false))
		mock.ExpectExec("INSERT INTO checkout_attempts").WithArgs(sqlmock.AnyArg(), userID, tariffID.String()+"|3", 199.0, "test", sqlmock.AnyArg(), nil).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO payments")).WithArgs(sqlmock.AnyArg(), userID, 199.0, tariffID.String()+"|3", sqlmock.AnyArg(), sqlmock.AnyArg(), "test").WillReturnResult(sqlmock.NewResult(1, 1))

		mock.ExpectExec("UPDATE checkout_attempts").WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		mock.ExpectExec("DELETE FROM operation_leases").WithArgs("checkout:"+userID.String(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))

		res, err := billing.CreateSubscriptionInvoice(context.Background(), payManager, userID, "user", "bot", tariffID)
		require.NoError(t, err)
		assert.Equal(t, "Standard", res.TariffName)
		assert.NotEmpty(t, res.PayURL)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestExecuteSubscriptionPurchase(t *testing.T) {
	_, billing, mock := setupBillingTestEnv(t)
	userID := uuid.New()
	tariffID := uuid.New()
	txID := "tx_test_sub_purchase"

	t.Run("Успешное исполнение покупки", func(t *testing.T) {
		mock.ExpectBegin()

		mock.ExpectQuery(regexp.QuoteMeta("SELECT transaction_id, user_id, amount, status, target_tariff, created_at, order_snapshot FROM payments WHERE transaction_id = $1 FOR UPDATE")).
			WithArgs(txID).WillReturnRows(sqlmock.NewRows([]string{"transaction_id", "user_id", "amount", "status", "target_tariff", "created_at", "order_snapshot"}).
			AddRow(txID, userID, 199.0, "paid", tariffID.String()+"|3", time.Now(), fmt.Sprintf(`{"id":"%s","duration_days":30,"included_devices":3,"price":199}`, tariffID)))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, serial_id")).WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{
			"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed",
		}).AddRow(userID, 1, 12345, "test@mail.ru", "user", "vpn", "sub", time.Now(), sql.NullTime{}, 0, true, 3, 0, tariffID, "", true, true))

		mock.ExpectExec(regexp.QuoteMeta("UPDATE users SET expire_at = $1")).WithArgs(sqlmock.AnyArg(), userID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec("UPDATE users SET entitled_squads").WithArgs(sqlmock.AnyArg(), userID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(regexp.QuoteMeta("UPDATE users SET tariff_id = $1")).WithArgs(tariffID, userID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(regexp.QuoteMeta("UPDATE users SET devices_count = $1")).WithArgs(3, userID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(regexp.QuoteMeta("UPDATE payments SET status = $1")).WithArgs("provisioning", txID).WillReturnResult(sqlmock.NewResult(1, 1))

		mock.ExpectCommit()

		mock.ExpectExec(regexp.QuoteMeta("UPDATE payments SET status = 'fulfilled'")).WithArgs(txID).WillReturnResult(sqlmock.NewResult(1, 1))

		// ИСПРАВЛЕНО: "Оплачен тариф"
		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO user_logs")).WithArgs(userID, "buy_tariff", "Оплачен тариф", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))

		err := billing.ExecuteSubscriptionPurchase(context.Background(), txID, userID, tariffID, 3)
		assert.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
