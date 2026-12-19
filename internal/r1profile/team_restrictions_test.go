package r1profile

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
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
	"strconv"
	"testing"
	"time"
)

func TestRestrictiveTeamActualHTTPAuthCASDeleteRollbackAndPendingPromotion(t *testing.T) {
	for _, scenario := range []string{"success", "outage", "missing_journal", "audit_failure", "revoked_actor", "snapshot"} {
		t.Run(scenario, func(t *testing.T) {
			f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
			repo := repository.New(testutil.Postgres(t))
			addr := os.Getenv("INTEGRATION_REDIS_ADDR")
			require.NotEmpty(t, addr)
			sm := state.New(addr)
			t.Cleanup(func() { _ = sm.Client().Close() })
			now := time.Now().UTC().Truncate(time.Second)
			clock := func() time.Time { return now }
			epoch := uuid.NewString()
			skew := time.Second
			_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
			require.NoError(t, err)
			owner := &repository.AdminUser{Login: "owner", PasswordHash: "unused", Role: "admin", Name: "Synthetic"}
			require.NoError(t, repo.AdminUser.Create(t.Context(), owner))
			target := &repository.AdminUser{Login: "target", PasswordHash: "unused", Role: "admin", Name: "Synthetic"}
			require.NoError(t, repo.AdminUser.Create(t.Context(), target))
			target, err = repo.AdminUser.GetByID(t.Context(), target.ID)
			require.NoError(t, err)
			for _, id := range []int{owner.ID, target.ID} {
				_, err = repo.DB().Exec(`INSERT INTO admin_mfa(admin_id,secret,enabled) VALUES($1,'preserved-target-cipher',false)`, id)
				require.NoError(t, err)
			}
			key, err := rsa.GenerateKey(rand.Reader, 3072)
			require.NoError(t, err)
			sealer, err := recovery.NewSealer(&key.PublicKey, []byte("0123456789abcdef0123456789abcdef"))
			require.NoError(t, err)
			local, err := recovery.NewLocalStore(filepath.Join(t.TempDir(), "vault"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = local.Close() })
			vault := &logoutVault{LocalStore: local}
			vault.before = func() {
				_, e := repo.AdminUser.GetByID(t.Context(), target.ID)
				require.NoError(t, e, "intent precedes local delete")
			}
			guard, err := recovery.NewGuard(sealer, vault, "VAULT-01")
			require.NoError(t, err)
			var records []recovery.SecurityIntent
			journal, err := recovery.NewSecurityJournal(guard, func(ctx context.Context, i recovery.SecurityIntent) error {
				p := actor.FromContext(ctx)
				if p.Authorize(actor.Owner, "") != nil || p.ID != strconv.Itoa(owner.ID) || i.Kind != "role_remove" {
					return actor.ErrForbidden
				}
				require.Equal(t, repository.AdminSecuritySubject(target), i.SubjectID)
				records = append(records, i)
				return nil
			}, clock)
			require.NoError(t, err)
			if scenario == "missing_journal" || scenario == "snapshot" {
				journal = nil
			}
			cfg := &config.Config{JWTAdminSecret: matrixKey, JWTUserSecret: matrixKey}
			authService := service.NewAuthService(repo, sm, &assemblyOTP{}, nil)
			links := service.NewAccountLinkService(repo, sm, nil, nil)
			services := &service.Services{Auth: authService, AccountLink: links}
			runtime, err := AssembleSessions(SessionConfig{SnapshotRestore: scenario == "snapshot", Primary: f.DB, Repo: repo, VerifiedSkew: &skew, Now: clock, Config: cfg, Auth: authService, Links: links, SecurityJournal: journal,
				Web: web.NewHandler(cfg, repo, services, nil, nil, sm, nil, nil, nil), Admin: admin.NewHandler(cfg, repo, services, nil, sm, nil), Bot: bot.NewHandler(cfg, repo, services, nil, sm, nil, nil)})
			require.NoError(t, err)
			policy, err := runtime.Reader.ReadSessionPolicy(t.Context())
			require.NoError(t, err)
			token, err := policy.IssueAdmin(matrixKey, owner.ID, owner.Login, "admin", now, time.Hour)
			require.NoError(t, err)
			revision, err := repo.OwnerTeamRevision(t.Context(), *target)
			require.NoError(t, err)
			remove := func(id int, revision string) *httptest.ResponseRecorder {
				req := httptest.NewRequest("DELETE", "/api/admin/team?id="+strconv.Itoa(id), nil)
				req.Header.Set("If-Match", revision)
				req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
				out := httptest.NewRecorder()
				runtime.HTTP.ServeHTTP(out, req)
				return out
			}
			response := remove(owner.ID, revision)
			require.Equal(t, 409, response.Code, response.Body.String())
			require.Empty(t, records)
			response = remove(target.ID, "stale")
			require.Equal(t, 409, response.Code, response.Body.String())
			require.Empty(t, records)
			if scenario == "revoked_actor" {
				_, err = repo.DB().Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, owner.ID)
				require.NoError(t, err)
			}
			if scenario == "outage" {
				vault.outage.Store(true)
			}
			if scenario == "audit_failure" {
				_, err = repo.DB().Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_team_fault CHECK(resource<>'team') NOT VALID`)
				require.NoError(t, err)
			}
			response = remove(target.ID, revision)
			if scenario == "revoked_actor" {
				require.Equal(t, 403, response.Code, response.Body.String())
				require.Empty(t, records)
				return
			}
			if scenario == "success" || scenario == "snapshot" {
				require.Equal(t, 200, response.Code, response.Body.String())
				if scenario == "snapshot" {
					require.Empty(t, records)
				} else {
					require.Len(t, records, 1)
				}
				_, err = repo.AdminUser.GetByID(t.Context(), target.ID)
				require.ErrorIs(t, err, sql.ErrNoRows)
				var count int
				require.NoError(t, repo.DB().QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='team' AND action='delete'`).Scan(&count))
				require.Equal(t, 1, count)
				held, err := runtime.Reader.ReadSessionPolicy(t.Context())
				require.NoError(t, err)
				require.False(t, held.Hold)
			} else {
				require.Equal(t, 503, response.Code, response.Body.String())
				_, err = repo.AdminUser.GetByID(t.Context(), target.ID)
				require.NoError(t, err, "unconfirmed/rolled-back delete remains but is denied")
				denied, err := repo.AdminSecurityDenied(t.Context(), target.ID)
				require.NoError(t, err)
				require.True(t, denied)
				held, err := runtime.Reader.ReadSessionPolicy(t.Context())
				require.NoError(t, err)
				require.True(t, held.Hold)
				require.Equal(t, epoch, held.Epoch)
				m, err := repo.AdminMFA(t.Context(), target.ID)
				require.NoError(t, err)
				require.Equal(t, "preserved-target-cipher", m.EncryptedSecret)
				var state string
				require.NoError(t, repo.DB().QueryRow(`SELECT protection_state FROM security_restrictions WHERE kind='role_remove'`).Scan(&state))
				require.Equal(t, "pending", state)
				if len(records) == 1 {
					// Projection-level simulation of a separately VERIFIED owner's same event.
					// This does not constitute real external inventory/custody proof.
					vault.before = nil
					require.NoError(t, repo.ReplaySecurityRestriction(t.Context(), epoch, records[0]))
					require.NoError(t, repo.PendingSecurityRestriction(t.Context(), epoch, records[0]))
					require.NoError(t, repo.DB().QueryRow(`SELECT protection_state FROM security_restrictions WHERE operation_id=$1`, records[0].OperationID).Scan(&state))
					require.Equal(t, "confirmed", state)
					conflict := records[0]
					conflict.Revision++
					require.ErrorIs(t, repo.ReplaySecurityRestriction(t.Context(), epoch, conflict), recovery.ErrConflict)
				}
			}
			m, err := repo.AdminMFA(t.Context(), owner.ID)
			require.NoError(t, err)
			require.Equal(t, "preserved-target-cipher", m.EncryptedSecret)
		})
	}
}
