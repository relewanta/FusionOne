package bot

import (
	"database/sql"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/repository"
	"testing"
	"time"
)

func TestStartMessageStateAndOpenButton(t *testing.T) {
	now := time.Now()
	p := repository.DefaultNotificationPreferences()
	user := &repository.User{IsActive: true}
	_, action, label := startMessage(user, p, now)
	require.Equal(t, "billing", action)
	require.Equal(t, "Выбрать подписку", label)
	user.ExpireAt = sql.NullTime{Valid: true, Time: now.Add(time.Hour)}
	_, action, label = startMessage(user, p, now)
	require.Equal(t, "setup", action)
	menu := UserMainMenu("https://example.test/app", action, label)
	require.Equal(t, "Открыть", menu.InlineKeyboard[1][0].Text)
	user.OnboardingCompleted = true
	_, action, label = startMessage(user, p, now)
	require.Equal(t, "home", action)
	require.Equal(t, "Открыть", label)
	user.ExpireAt.Time = now.Add(-time.Hour)
	_, action, label = startMessage(user, p, now)
	require.Equal(t, "billing", action)
	require.Equal(t, "Продлить подписку", label)
}
