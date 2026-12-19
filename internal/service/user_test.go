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

func setupUserTestEnv(t *testing.T) (*config.Config, *repository.Repository, *UserService, sqlmock.Sqlmock) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)

	cfg := &config.Config{
		TrialDays:  3,
		UserDomain: "https://user.example.com",
		SubBaseURL: "https://sub.domain.com",
	}

	repo := repository.New(db)
	vpn := NewVPNService(cfg, repo, nil)
	userSvc := NewUserService(cfg, repo, vpn)

	return cfg, repo, userSvc, mock
}

func TestActivatePromo(t *testing.T) {
	_, _, userSvc, mock := setupUserTestEnv(t)
	userID := uuid.New()

	t.Run("Успешная активация промокода на скидку", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta("SELECT expires_at, COALESCE(only_new, false), current_uses, max_uses, promo_type, reward_value, tariff_ids FROM promocodes WHERE code = $1 FOR UPDATE")).
			WithArgs("DISCOUNT20").WillReturnRows(sqlmock.NewRows([]string{"expires_at", "only_new", "current_uses", "max_uses", "promo_type", "reward_value", "tariff_ids"}).AddRow(sql.NullTime{}, false, 0, 50, "discount", 20, "{}"))

		mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS(SELECT 1 FROM user_promocodes WHERE user_id = $1 AND code = $2)")).
			WithArgs(userID, "DISCOUNT20").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))

		mock.ExpectExec(regexp.QuoteMeta("UPDATE users SET active_discount")).WithArgs(20, sqlmock.AnyArg(), "DISCOUNT20", sqlmock.AnyArg(), userID).WillReturnResult(sqlmock.NewResult(1, 1))

		mock.ExpectQuery(regexp.QuoteMeta("UPDATE promocodes SET current_uses = current_uses + 1 WHERE code = $1 RETURNING promo_type, reward_value")).
			WithArgs("DISCOUNT20").WillReturnRows(sqlmock.NewRows([]string{"promo_type", "reward_value"}).AddRow("discount", 20.0))

		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO user_promocodes")).WithArgs(userID, "DISCOUNT20", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))

		mock.ExpectCommit()

		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO user_logs")).WithArgs(userID, "promo_used", "Активирован промокод: DISCOUNT20", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))

		res, msgKey, err := userSvc.ActivatePromo(context.Background(), userID, "discount20")
		require.NoError(t, err)
		assert.Empty(t, msgKey)
		require.NotNil(t, res)
		assert.Equal(t, PromoTypeDiscount, res.Type)
		assert.Equal(t, 20, res.Value)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Срок действия промокода истек", func(t *testing.T) {
		expiredTime := time.Now().UTC().Add(-24 * time.Hour)

		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta("SELECT expires_at, COALESCE(only_new, false), current_uses, max_uses, promo_type, reward_value, tariff_ids FROM promocodes WHERE code = $1 FOR UPDATE")).
			WithArgs("EXPIRED").
			WillReturnRows(sqlmock.NewRows([]string{"expires_at", "only_new", "current_uses", "max_uses", "promo_type", "reward_value", "tariff_ids"}).
				AddRow(expiredTime, false, 0, 100, "days", 7, "{}"))
		mock.ExpectRollback()

		res, msgKey, err := userSvc.ActivatePromo(context.Background(), userID, "EXPIRED")
		assert.Error(t, err)
		assert.Nil(t, res)
		assert.Equal(t, "bot.other.promo_expired", msgKey)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
