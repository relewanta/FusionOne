package repository

import (
	"context"
	"database/sql"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeAccounts(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := New(db)

	// Используем статичные UUID для предсказуемой сортировки при лексикографическом сравнении
	primaryID := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	secondaryID := uuid.MustParse("00000000-0000-0000-0000-000000000002")
	tariffID := uuid.New()

	t.Run("Успешное слияние аккаунтов с защитой от фарминга дней", func(t *testing.T) {
		mock.ExpectBegin()

		// 1. Блокировки FOR UPDATE в отсортированном порядке
		mock.ExpectQuery(regexp.QuoteMeta("SELECT 1 FROM users WHERE id = $1 FOR UPDATE")).
			WithArgs(primaryID).WillReturnRows(sqlmock.NewRows([]string{"?column?"}).AddRow(1))
		mock.ExpectQuery(regexp.QuoteMeta("SELECT 1 FROM users WHERE id = $1 FOR UPDATE")).
			WithArgs(secondaryID).WillReturnRows(sqlmock.NewRows([]string{"?column?"}).AddRow(1))

		// 2. Чтение данных
		mock.ExpectQuery(regexp.QuoteMeta("SELECT COALESCE(devices_count, 0), scheduled_device_limit, expire_at, telegram_id, tg_username, email, web_token, onboarding_completed, tariff_id FROM users WHERE id = $1")).
			WithArgs(primaryID).
			WillReturnRows(sqlmock.NewRows([]string{
				"devices_count", "scheduled_device_limit", "expire_at", "telegram_id", "tg_username", "email", "web_token", "onboarding_completed", "tariff_id",
			}).AddRow(3, 0, sql.NullTime{}, nil, "", "primary@mail.com", "token_p", false, nil))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT COALESCE(devices_count, 0), scheduled_device_limit, expire_at, telegram_id, tg_username, email, web_token, onboarding_completed, tariff_id FROM users WHERE id = $1")).
			WithArgs(secondaryID).
			WillReturnRows(sqlmock.NewRows([]string{
				"devices_count", "scheduled_device_limit", "expire_at", "telegram_id", "tg_username", "email", "web_token", "onboarding_completed", "tariff_id",
			}).AddRow(5, 0, sql.NullTime{}, 12345, "sec_tg", nil, "token_s", true, tariffID))

		mock.ExpectExec("SELECT merge_promo_discount").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("UPDATE tickets SET status='closed'").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO subscription_aliases").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("UPDATE subscription_aliases").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("UPDATE support_notifications").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO support_read_cursors").WithArgs("user:"+primaryID.String(), "user:"+secondaryID.String()).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("DELETE FROM support_read_cursors").WithArgs("user:" + secondaryID.String()).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO mailing_deliveries").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		// 3. Update Foreign Keys
		mock.ExpectExec("SELECT merge_customer_preferences").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(regexp.QuoteMeta("UPDATE tickets SET user_id = $1 WHERE user_id = $2")).WithArgs(primaryID, secondaryID.String()).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(regexp.QuoteMeta("UPDATE ticket_messages SET sender_id = $1 WHERE sender_id = $2 AND sender_type = 'user'")).WithArgs(primaryID, secondaryID.String()).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(regexp.QuoteMeta("UPDATE payments SET user_id = $1 WHERE user_id = $2")).WithArgs(primaryID, secondaryID.String()).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec("UPDATE notification_outbox SET user_id").WithArgs(primaryID, secondaryID.String()).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("UPDATE notification_consent_events SET user_id").WithArgs(primaryID, secondaryID.String()).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("UPDATE checkout_attempts SET user_id").WithArgs(primaryID, secondaryID.String()).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(regexp.QuoteMeta("UPDATE user_logs SET user_id = $1 WHERE user_id = $2")).WithArgs(primaryID, secondaryID.String()).WillReturnResult(sqlmock.NewResult(1, 1))

		// 4. Перенос связей
		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO user_benefits")).WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(regexp.QuoteMeta("DELETE FROM user_benefits WHERE user_id = $1")).WithArgs(secondaryID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO automation_executions")).WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(regexp.QuoteMeta("DELETE FROM automation_executions WHERE user_id = $1")).WithArgs(secondaryID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO user_promocodes")).WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec(regexp.QuoteMeta("DELETE FROM user_promocodes WHERE user_id = $1")).WithArgs(secondaryID).WillReturnResult(sqlmock.NewResult(1, 1))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM bypass_accounts WHERE user_id IN ($1,$2)")).WithArgs(primaryID, secondaryID).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		mock.ExpectExec("INSERT INTO vpn_cleanup").WithArgs(secondaryID, primaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("UPDATE users SET entitled_squads=").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("SELECT merge_onboarding_state").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO automation_pending").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO support_upload_usage").WithArgs(primaryID, secondaryID).WillReturnResult(sqlmock.NewResult(0, 1))
		// 5. Delete Secondary
		mock.ExpectExec(regexp.QuoteMeta("DELETE FROM users WHERE id = $1")).WithArgs(secondaryID).WillReturnResult(sqlmock.NewResult(1, 1))

		// 6. Update Primary User
		mock.ExpectExec(regexp.QuoteMeta("UPDATE users SET devices_count = $1, scheduled_device_limit = $2, expire_at = $3, telegram_id = $4, tg_username = $5, email = $6, web_token = $7, onboarding_completed = $8, tariff_id = $9 WHERE id = $10")).
			WithArgs(5, 0, nil, 12345, "sec_tg", "primary@mail.com", "token_p", true, tariffID, primaryID).
			WillReturnResult(sqlmock.NewResult(1, 1))

		// 7. Insert Log
		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO user_logs")).WithArgs(primaryID, "account_merge", sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))

		mock.ExpectCommit()

		err = repo.WithTx(context.Background(), func(txRepo *Repository) error {
			return txRepo.User.MergeAccounts(context.Background(), primaryID, secondaryID)
		})

		assert.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
