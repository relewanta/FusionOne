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

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

func userRow(id uuid.UUID, tariff *uuid.UUID) *sqlmock.Rows {
	var tID interface{}
	if tariff != nil {
		tID = *tariff
	}
	return sqlmock.NewRows([]string{
		"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed",
	}).AddRow(id, 1, 12345, "test@mail.ru", "user", "", "", time.Now(), sql.NullTime{}, 0, true, 3, 0, tID, "", true, true)
}

func TestBenefitService(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	cfg := &config.Config{TrialDays: 3, SubBaseURL: "https://sub.domain.com"}
	repo := repository.New(db)
	vpn := &integrationVPN{}
	benefitSvc := NewBenefitService(cfg, repo, vpn, nil)

	userID := uuid.New()

	t.Run("Успешная первичная выдача (initial_trial)", func(t *testing.T) {
		mock.ExpectQuery("SELECT key, value FROM settings").WillReturnRows(
			sqlmock.NewRows([]string{"key", "value"}).AddRow("trial_enabled", "true"),
		)
		mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM user_legal_acceptances").WithArgs(userID, sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		mock.ExpectQuery("SELECT days,devices,attempts,last_error,error_code,bypass_bytes").WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{"days", "devices", "attempts", "last_error", "error_code", "bypass_bytes"}).AddRow(3, 3, 0, "", "", 0))
		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, serial_id")).WithArgs(userID).WillReturnRows(userRow(userID, nil))
		mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM payments").WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
		mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO user_benefits")).
			WithArgs(userID, "initial_trial", "Стартовый пробный период", 3).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))

		// UpdateExpireAt
		mock.ExpectExec(regexp.QuoteMeta("UPDATE users SET expire_at = $1 WHERE id = $2")).WithArgs(sqlmock.AnyArg(), userID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec("UPDATE users SET devices_count").WithArgs(3, userID).WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO user_logs")).WithArgs(userID, "initial_trial_granted", "Выдан стартовый бонус: 3 дней", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))

		err := benefitSvc.GrantInitialBenefit(context.Background(), userID)
		assert.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
