package repository_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
)

func TestR1MailingRecipientsRequirePersistedMarketingOptIn(t *testing.T) {
	f := testutil.R1PaidDevices(t, func(ctx context.Context, db *sql.DB) error {
		return v1candidate.InstallFresh(ctx, db)
	})
	ctx := context.Background()
	_, err := f.DB.ExecContext(ctx, `UPDATE users SET telegram_id=123456,verified_email='buyer@example.test' WHERE id=$1`, f.Owner)
	require.NoError(t, err)
	_, err = f.DB.ExecContext(ctx, `INSERT INTO benefit_preferences(user_id,marketing,changed_at,marketing_consent_at)
	 VALUES($1,true,$2,$2)`, f.Owner, time.Now().UTC())
	require.NoError(t, err)
	_, err = f.DB.ExecContext(ctx, `INSERT INTO benefit_preferences(user_id,marketing,changed_at)
	 VALUES($1,true,$2)`, f.OtherOwner, time.Now().UTC())
	require.NoError(t, err)
	users, err := repository.New(f.DB).User.GetActiveUsersBatch(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, users, 1)
	ownerID, err := uuid.Parse(f.Owner)
	require.NoError(t, err)
	otherOwnerID, err := uuid.Parse(f.OtherOwner)
	require.NoError(t, err)
	require.Equal(t, ownerID, users[0].ID)
	require.Equal(t, int64(123456), users[0].TelegramID.Int64)
	require.Equal(t, "buyer@example.test", users[0].Email.String)
	allowed, err := repository.New(f.DB).MarketingAllowed(ctx, ownerID)
	require.NoError(t, err)
	require.True(t, allowed)
	allowed, err = repository.New(f.DB).MarketingAllowed(ctx, otherOwnerID)
	require.NoError(t, err)
	require.False(t, allowed)
}
