package service_test

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

func TestRestoreLinkSQLRedisEpochIsolationConflictAndSingleUse(t *testing.T) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	db := testutil.Postgres(t)
	repo := repository.New(db)
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	epoch := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, f.Now.Add(-time.Minute))
	require.NoError(t, err)
	skew := time.Second
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	legacy := service.NewAccountLinkService(repo, sm, nil, nil)
	links, err := legacy.WithR1RestoreSessions(reader, func() time.Time { return *f.Now })
	require.NoError(t, err)
	primary, err := repo.User.EnsureUserEmail(t.Context(), uuid.NewString()+"@example.test")
	require.NoError(t, err)
	old, err := legacy.GenerateTelegramLinkToken(t.Context(), primary.ID)
	require.NoError(t, err)
	_, err = links.ProcessTelegramLink(t.Context(), old, 99090001, "fixture")
	require.ErrorIs(t, err, service.ErrInvalidLinkToken)
	token, err := links.GenerateTelegramLinkToken(t.Context(), primary.ID)
	require.NoError(t, err)
	_, err = legacy.ProcessTelegramLink(t.Context(), token, 99090001, "fixture")
	require.ErrorIs(t, err, service.ErrInvalidLinkToken)
	var successes atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, e := links.ProcessTelegramLink(context.Background(), token, 99090001, "fixture")
			if e == nil {
				successes.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	require.EqualValues(t, 1, successes.Load())
	linked, err := repo.User.GetByTelegramID(t.Context(), 99090001)
	require.NoError(t, err)
	require.Equal(t, primary.ID, linked.ID)
	secondary, err := repo.User.EnsureUserTelegram(t.Context(), 99090002, "secondary")
	require.NoError(t, err)
	before := restoreLinkRows(t, db, primary.ID, secondary.ID)
	conflict, err := links.GenerateTelegramLinkToken(t.Context(), primary.ID)
	require.NoError(t, err)
	key := "tg_link:r1:" + epoch + ":" + conflict
	ttl := sm.Client().PTTL(t.Context(), key).Val()
	_, err = links.ProcessTelegramLink(t.Context(), conflict, 99090002, "secondary")
	require.ErrorIs(t, err, repository.ErrIdentityConflict)
	require.JSONEq(t, string(before), string(restoreLinkRows(t, db, primary.ID, secondary.ID)))
	remaining := sm.Client().PTTL(t.Context(), key).Val()
	require.Greater(t, remaining, time.Duration(0))
	require.LessOrEqual(t, remaining, ttl, "conflict does not renew proof lifetime")
	next := uuid.NewString()
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1 WHERE singleton`, next)
	require.NoError(t, err)
	_, err = links.ProcessTelegramLink(t.Context(), conflict, 99090003, "new")
	require.ErrorIs(t, err, service.ErrInvalidLinkToken)
	_, err = repo.User.GetByTelegramID(t.Context(), 99090003)
	require.ErrorIs(t, err, sql.ErrNoRows)
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	require.NoError(t, err)
	_, err = links.GenerateTelegramLinkToken(t.Context(), primary.ID)
	require.Error(t, err)
}

func restoreLinkRows(t *testing.T, db *sql.DB, a, b uuid.UUID) []byte {
	t.Helper()
	var raw []byte
	require.NoError(t, db.QueryRow(`SELECT jsonb_agg(to_jsonb(u) ORDER BY id) FROM users u WHERE id IN ($1,$2)`, a, b).Scan(&raw))
	return raw
}
