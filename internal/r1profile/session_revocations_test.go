package r1profile

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"remnawave-fusion/internal/bot"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type logoutVault struct {
	*recovery.LocalStore
	before func()
	outage atomic.Bool
	writes atomic.Int32
}

func (v *logoutVault) Facts(context.Context) (recovery.StoreFacts, error) {
	return recovery.StoreFacts{Private: true, WriteOnce: true, OffNode: true, DataPolicyRef: "VAULT-01", EvidenceRef: "synthetic-only"}, nil
}
func (v *logoutVault) PutIfAbsent(ctx context.Context, e recovery.Envelope) (recovery.Stored, error) {
	if v.before != nil {
		v.before()
	}
	if v.outage.Load() {
		return recovery.Stored{}, errors.New("synthetic vault outage")
	}
	v.writes.Add(1)
	return v.LocalStore.PutIfAbsent(ctx, e)
}
func TestRestrictiveLogoutActualUserAdminHTTPConcurrencyAndPendingHold(t *testing.T) {
	for _, kind := range []string{"user", "admin"} {
		t.Run(kind, func(t *testing.T) {
			f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
			repo := repository.New(testutil.Postgres(t))
			addr := os.Getenv("INTEGRATION_REDIS_ADDR")
			require.NotEmpty(t, addr)
			sm := state.New(addr)
			t.Cleanup(func() { _ = sm.Client().Close() })
			now := time.Now().UTC().Truncate(time.Second)
			epoch := uuid.NewString()
			clock := func() time.Time { return now }
			skew := time.Second
			_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
			require.NoError(t, err)
			cfg := &config.Config{JWTUserSecret: matrixKey, JWTAdminSecret: matrixKey}
			owner, err := repo.User.EnsureUserEmail(t.Context(), uuid.NewString()+"@example.test")
			require.NoError(t, err)
			a := &repository.AdminUser{Login: "logout-fixture", PasswordHash: "unused", Role: "admin", Name: "Synthetic"}
			require.NoError(t, repo.AdminUser.Create(t.Context(), a))
			key, err := rsa.GenerateKey(rand.Reader, 3072)
			require.NoError(t, err)
			seal, err := recovery.NewSealer(&key.PublicKey, []byte("0123456789abcdef0123456789abcdef"))
			require.NoError(t, err)
			local, err := recovery.NewLocalStore(filepath.Join(t.TempDir(), "vault"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = local.Close() })
			vault := &logoutVault{LocalStore: local}
			guard, err := recovery.NewGuard(seal, vault, "VAULT-01")
			require.NoError(t, err)
			journal, err := recovery.NewSecurityJournal(guard, func(ctx context.Context, i recovery.SecurityIntent) error {
				p := actor.FromContext(ctx)
				if (i.SubjectKind == "user" && p.Kind != actor.User) || (i.SubjectKind == "admin" && p.Kind != actor.Staff) || i.Kind != "logout" {
					return actor.ErrForbidden
				}
				return nil
			}, clock)
			require.NoError(t, err)
			authService := service.NewAuthService(repo, sm, &assemblyOTP{}, nil)
			links := service.NewAccountLinkService(repo, sm, nil, nil)
			services := &service.Services{Auth: authService, AccountLink: links}
			runtime, err := AssembleSessions(SessionConfig{Primary: f.DB, VerifiedSkew: &skew, Now: clock, Config: cfg, Repo: repo, Auth: authService, Links: links, SecurityJournal: journal,
				Web: web.NewHandler(cfg, repo, services, nil, nil, sm, nil, nil, nil), Admin: admin.NewHandler(cfg, repo, services, nil, sm, nil), Bot: bot.NewHandler(cfg, repo, services, nil, sm, nil, nil)})
			require.NoError(t, err)
			p, err := runtime.Reader.ReadSessionPolicy(t.Context())
			require.NoError(t, err)
			issue := func() string {
				var token string
				var e error
				if kind == "user" {
					token, e = p.IssueUser(matrixKey, owner.ID, "", now, time.Hour)
				} else {
					token, e = p.IssueAdmin(matrixKey, a.ID, a.Login, a.Role, now, time.Hour)
				}
				require.NoError(t, e)
				return token
			}
			token := issue()
			countToken := func(token string) int {
				var n int
				require.NoError(t, repo.DB().QueryRow(`SELECT count(*) FROM revoked_sessions WHERE token_hash=$1`, repository.SessionTokenDigest(token)).Scan(&n))
				return n
			}
			vault.before = func() { require.Zero(t, countToken(token), "external record must precede first local tombstone") }
			path := "/api/auth/logout"
			if kind == "admin" {
				path = "/api/admin/logout"
			}
			logout := func(token string) *httptest.ResponseRecorder {
				r := httptest.NewRequest("POST", path, nil)
				r.AddCookie(&http.Cookie{Name: kind + "_token", Value: token})
				w := httptest.NewRecorder()
				runtime.HTTP.ServeHTTP(w, r)
				return w
			}
			response := logout(token)
			require.Equal(t, 200, response.Code, response.Body.String())
			require.Equal(t, 1, countToken(token))
			require.EqualValues(t, 1, vault.writes.Load())
			vault.before = nil
			// Direct use-case concurrency exercises the SAME adapter after its real HTTP
			// dispatch. Each retry is restrictive; SQL keeps exactly one token tombstone.
			facade, err := service.NewSessionRevocations(repo, runtime.Reader, journal, runtime.Reader.EmergencySecurity, matrixKey, matrixKey, clock)
			require.NoError(t, err)
			var group sync.WaitGroup
			failures := make(chan error, 4)
			for i := 0; i < 4; i++ {
				group.Add(1)
				go func() { defer group.Done(); failures <- facade.Logout(context.Background(), kind, token) }()
			}
			group.Wait()
			close(failures)
			for e := range failures {
				require.NoError(t, e)
			}
			require.Equal(t, 1, countToken(token))
			current, err := runtime.Reader.ReadSessionPolicy(t.Context())
			require.NoError(t, err)
			require.False(t, current.Hold)
			vault.outage.Store(true)
			next := issue()
			response = logout(next)
			require.Equal(t, 503, response.Code, response.Body.String())
			require.Equal(t, 1, countToken(next))
			current, err = runtime.Reader.ReadSessionPolicy(t.Context())
			require.NoError(t, err)
			require.True(t, current.Hold)
			require.Equal(t, epoch, current.Epoch)
			var pending int
			require.NoError(t, repo.DB().QueryRow(`SELECT count(*) FROM security_restrictions WHERE protection_state='pending' AND kind='logout'`).Scan(&pending))
			require.Equal(t, 1, pending)
			// Invalid old-epoch token is denied before any journal write.
			writes := vault.writes.Load()
			require.Error(t, facade.Logout(t.Context(), kind, next))
			require.Equal(t, writes, vault.writes.Load())
		})
	}
}
