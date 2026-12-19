package repository

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/testutil"
	"testing"
)

func TestAutomaticTimezonePreservesNotificationChoices(t *testing.T) {
	db := testutil.Postgres(t)
	repo := New(db)
	ctx := context.Background()
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id)VALUES($1)`, id)
	require.NoError(t, err)
	require.Error(t, repo.SyncNotificationTimezone(ctx, id, "../../etc/passwd"))
	require.Error(t, repo.SyncNotificationTimezone(ctx, id, "Local"))
	require.Error(t, repo.SyncNotificationTimezone(ctx, id, ""))
	require.NoError(t, repo.SyncNotificationTimezone(ctx, id, "Asia/Yekaterinburg"))
	p, err := repo.NotificationPreferences(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "Asia/Yekaterinburg", p.Timezone)
	require.False(t, p.Marketing)
	p.Marketing = true
	p.Reminders = false
	p.QuietHours = true
	p.QuietStart = 23
	p.QuietEnd = 8
	require.NoError(t, repo.SaveNotificationPreferences(ctx, id, p))
	before, err := repo.NotificationPreferences(ctx, id)
	require.NoError(t, err)
	require.NoError(t, repo.SyncNotificationTimezone(ctx, id, "Asia/Yekaterinburg"))
	same, err := repo.NotificationPreferences(ctx, id)
	require.NoError(t, err)
	require.Equal(t, before, same, "same timezone must not invalidate a user's pending edit")
	require.NoError(t, repo.SyncNotificationTimezone(ctx, id, "Europe/Kaliningrad"))
	after, err := repo.NotificationPreferences(ctx, id)
	require.NoError(t, err)
	require.True(t, after.Marketing)
	require.False(t, after.Reminders)
	require.True(t, after.QuietHours)
	require.Equal(t, 23, after.QuietStart)
	require.Equal(t, 8, after.QuietEnd)
	require.Equal(t, before.Revision+1, after.Revision)
	require.ErrorIs(t, repo.SaveNotificationPreferences(ctx, id, before), ErrNotificationConflict, "a stale whole-form save must not overwrite automatic timezone updates")
}
