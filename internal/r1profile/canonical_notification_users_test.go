package r1profile

import (
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCanonicalCustomerNotificationUserRead(t *testing.T) {
	f, _ := canonicalStartupFixture(t)
	id := uuid.MustParse(f.Owner)
	expiry := time.Date(2028, 3, 1, 12, 0, 0, 0, time.UTC)
	_, err := f.DB.Exec(`UPDATE users SET verified_email='buyer@example.test',telegram_id=123456,access_state='enabled',onboarding_completed=true WHERE id=$1`, id)
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO account_entitlement_projection(user_id,next_transition_at,due_at,last_effective_hash,generation,expiry_at,devices) VALUES($1,$2,$2,'fixture_notification_projection',1,$3,3) ON CONFLICT(user_id) DO UPDATE SET expiry_at=EXCLUDED.expiry_at`, id, expiry, expiry)
	require.NoError(t, err)

	users := canonicalNotificationUsers{db: f.DB}
	got, err := users.GetByID(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, "buyer@example.test", got.Email.String)
	require.Equal(t, int64(123456), got.TelegramID.Int64)
	require.True(t, got.IsActive)
	require.True(t, got.OnboardingCompleted)
	require.True(t, got.ExpireAt.Valid)
	require.True(t, expiry.Equal(got.ExpireAt.Time))

	got, err = users.GetByID(t.Context(), uuid.New())
	require.Nil(t, got)
	require.ErrorIs(t, err, sql.ErrNoRows)
}
