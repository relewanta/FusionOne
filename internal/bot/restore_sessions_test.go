package bot

import (
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

func TestRestoreBotLinkSQLRedisOldCallbackCannotCreateIdentity(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	db := testutil.Postgres(t)
	repo := repository.New(db)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	now := time.Now().UTC()
	clock := func() time.Time { return now }
	epoch := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
	require.NoError(t, err)
	skew := time.Second
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	links := service.NewAccountLinkService(repo, sm, nil, nil)
	scoped, err := links.WithR1RestoreSessions(reader, clock)
	require.NoError(t, err)
	base := &Handler{cfg: &config.Config{}, repo: repo, state: sm, services: &service.Services{AccountLink: links}}
	h, err := base.WithR1RestoreSessions(reader, links, clock)
	require.NoError(t, err)
	require.Nil(t, base.r1Sessions)
	primary, err := repo.User.EnsureUserEmail(t.Context(), uuid.NewString()+"@example.test")
	require.NoError(t, err)
	token, err := scoped.GenerateTelegramLinkToken(t.Context(), primary.ID)
	require.NoError(t, err)
	c := &r1LinkContext{consentContext: consentContext{user: &tele.User{ID: 991090001, Username: "fixture"}}, payload: token}
	require.NoError(t, h.handleProfile(c))
	name, data := sm.Get(c.user.ID)
	require.Equal(t, "confirm_tg_link", name)
	require.Equal(t, epoch+"|"+token, data)
	next := uuid.NewString()
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1 WHERE singleton`, next)
	require.NoError(t, err)
	c.payload = ""
	require.NoError(t, h.handleConfirmLink(c))
	_, err = repo.User.GetByTelegramID(t.Context(), c.user.ID)
	require.ErrorIs(t, err, sql.ErrNoRows, "old callback must not create even a secondary profile")
	token, err = scoped.GenerateTelegramLinkToken(t.Context(), primary.ID)
	require.NoError(t, err)
	c.payload = token
	require.NoError(t, h.handleProfile(c))
	c.payload = ""
	require.NoError(t, h.handleConfirmLink(c))
	linked, err := repo.User.GetByTelegramID(t.Context(), c.user.ID)
	require.NoError(t, err)
	require.Equal(t, primary.ID, linked.ID)
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	require.NoError(t, err)
	reached := false
	wrapped := h.restoreIngress(func(tele.Context) error { reached = true; return nil })
	require.NoError(t, wrapped(c))
	require.False(t, reached, "all registered consumers close before restored state")
}
