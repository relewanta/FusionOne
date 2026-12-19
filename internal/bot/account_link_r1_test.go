package bot

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"os"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
	"strings"
	"testing"
)

type r1LinkContext struct {
	consentContext
	payload string
}

func (c *r1LinkContext) Message() *tele.Message { return &tele.Message{Payload: c.payload} }
func (c *r1LinkContext) EditOrSend(what interface{}, _ ...interface{}) error {
	c.messages = append(c.messages, what.(string))
	return nil
}
func TestR1BotLinkDoesNotCreateSecondaryBeforeConfirmation(t *testing.T) {
	if os.Getenv("INTEGRATION_REDIS_ADDR") == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set; requires owned integration fixture")
	}
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr, "isolated Redis required")
	db := testutil.Postgres(t)
	repo := repository.New(db)
	ctx := context.Background()
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	primary, err := repo.User.EnsureUserEmail(ctx, uuid.NewString()+"@example.test")
	require.NoError(t, err)
	links := service.NewAccountLinkService(repo, sm, nil, nil)
	token, err := links.GenerateTelegramLinkToken(ctx, primary.ID)
	require.NoError(t, err)
	h := &Handler{cfg: &config.Config{UserDomain: "https://example.test", MiniAppURL: "https://example.test/app"}, repo: repo, state: sm, services: &service.Services{AccountLink: links}}
	c := &r1LinkContext{consentContext: consentContext{user: &tele.User{ID: 991234568, Username: "fixture"}}, payload: token}
	require.NoError(t, h.handleProfile(c))
	_, err = repo.User.GetByTelegramID(ctx, c.user.ID)
	require.ErrorIs(t, err, sql.ErrNoRows)
	require.Contains(t, c.messages[len(c.messages)-1], "Подтвердить")
	c.payload = "" // callback message is the confirmation, not the original /start command
	require.NoError(t, h.handleConfirmLink(c))
	linked, err := repo.User.GetByTelegramID(ctx, c.user.ID)
	require.NoError(t, err)
	require.Equal(t, primary.ID, linked.ID)
	require.Contains(t, strings.Join(c.messages, "\n"), "успешно")
	var users int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM users`).Scan(&users))
	require.Equal(t, 1, users)
}
