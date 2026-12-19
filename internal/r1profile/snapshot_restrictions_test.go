package r1profile

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/testutil"
)

func TestSnapshotLogoutSQLCommitsLocallyWithoutJournal(t *testing.T) {
	for _, kind := range []string{"user", "admin"} {
		t.Run(kind, func(t *testing.T) {
			f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
			repo := repository.New(testutil.Postgres(t))
			now := time.Now().UTC().Truncate(time.Second)
			epoch := uuid.NewString()
			_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
			require.NoError(t, err)
			skew := time.Second
			reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
			require.NoError(t, err)
			clock := func() time.Time { return now }
			s, err := service.NewSessionRevocations(repo, reader, nil, reader.EmergencySecurity, matrixKey, matrixKey, clock)
			require.NoError(t, err)
			s, err = s.WithSnapshotRestore()
			require.NoError(t, err)
			p, err := reader.ReadSessionPolicy(t.Context())
			require.NoError(t, err)
			var token string
			if kind == "user" {
				u, e := repo.User.EnsureUserEmail(t.Context(), uuid.NewString()+"@example.test")
				require.NoError(t, e)
				token, err = p.IssueUser(matrixKey, u.ID, "", now, time.Hour)
			} else {
				a := &repository.AdminUser{Login: "snapshot-admin", PasswordHash: "unused", Role: "admin", Name: "Synthetic"}
				require.NoError(t, repo.AdminUser.Create(t.Context(), a))
				token, err = p.IssueAdmin(matrixKey, a.ID, a.Login, a.Role, now, time.Hour)
			}
			require.NoError(t, err)
			require.Error(t, s.Logout(t.Context(), kind, "invalid-token"))
			var wg sync.WaitGroup
			errors := make(chan error, 8)
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); errors <- s.Logout(context.Background(), kind, token) }()
			}
			wg.Wait()
			close(errors)
			for e := range errors {
				require.NoError(t, e)
			}
			var n int
			require.NoError(t, repo.DB().QueryRow(`SELECT count(*) FROM revoked_sessions WHERE token_hash=$1`, repository.SessionTokenDigest(token)).Scan(&n))
			require.Equal(t, 1, n)
			require.NoError(t, repo.DB().QueryRow(`SELECT count(*) FROM security_restrictions`).Scan(&n))
			require.Zero(t, n, "ordinary snapshot mode creates no external-protection pending intent")
			current, e := reader.ReadSessionPolicy(t.Context())
			require.NoError(t, e)
			require.False(t, current.Hold)
			require.Equal(t, epoch, current.Epoch)
			// An existing hold must still deny even in snapshot mode.
			_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
			require.NoError(t, err)
			require.Error(t, s.Logout(t.Context(), kind, token))
		})
	}
}
