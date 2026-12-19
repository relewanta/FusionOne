package admin

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"path/filepath"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/testutil"
	"strconv"
	"testing"
	"time"
)

type restrictiveVault struct {
	*recovery.LocalStore
	before  func()
	outage  bool
	records int
}

func (v *restrictiveVault) Facts(context.Context) (recovery.StoreFacts, error) {
	return recovery.StoreFacts{Private: true, OffNode: true, WriteOnce: true, EvidenceRef: "synthetic-only", DataPolicyRef: "VAULT-01"}, nil
}
func (v *restrictiveVault) PutIfAbsent(ctx context.Context, e recovery.Envelope) (recovery.Stored, error) {
	if v.before != nil {
		v.before()
	}
	if v.outage {
		return recovery.Stored{}, errors.New("synthetic outage")
	}
	v.records++
	return v.LocalStore.PutIfAbsent(ctx, e)
}
func TestRestrictiveAdminSQLRecordsBeforePasswordCommitAndClosesOutage(t *testing.T) {
	for _, action := range []string{"password", "revoke_all"} {
		t.Run(action, func(t *testing.T) {
			db, h, ctx, id := restrictiveSecurityLab(t)
			f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
			epoch := uuid.NewString()
			now := time.Now().UTC()
			_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, now.Add(-time.Minute))
			require.NoError(t, err)
			skew := time.Second
			reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
			require.NoError(t, err)
			local, err := recovery.NewLocalStore(filepath.Join(t.TempDir(), "vault"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = local.Close() })
			vault := &restrictiveVault{LocalStore: local}
			key, err := rsa.GenerateKey(rand.Reader, 3072)
			require.NoError(t, err)
			sealer, err := recovery.NewSealer(&key.PublicKey, []byte("0123456789abcdef0123456789abcdef"))
			require.NoError(t, err)
			guard, err := recovery.NewGuard(sealer, vault, "VAULT-01")
			require.NoError(t, err)
			journal, err := recovery.NewSecurityJournal(guard, func(bound context.Context, i recovery.SecurityIntent) error {
				require.Equal(t, strconv.Itoa(id), actor.FromContext(bound).ID)
				require.Equal(t, "admin", i.SubjectKind)
				return nil
			}, time.Now)
			require.NoError(t, err)
			h.security, err = h.security.WithR1Restrictions(&service.AdminRestrictions{Journal: journal, Emergency: reader.EmergencySecurity})
			require.NoError(t, err)
			cmd := securityCommand(t, h, ctx, id, action)
			// Actual external write observes old committed local state, never new password.
			vault.before = func() {
				u, e := h.repo.AdminUser.GetByID(t.Context(), id)
				require.NoError(t, e)
				require.NoError(t, bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(cmd.Password)))
			}
			invalid := cmd
			invalid.Password = "wrong"
			_, err = h.security.Apply(ctx, id, invalid)
			require.ErrorIs(t, err, service.ErrCurrentPassword)
			require.Zero(t, vault.records)
			invalid = cmd
			invalid.ExpectedRevision = "stale"
			_, err = h.security.Apply(ctx, id, invalid)
			require.ErrorIs(t, err, repository.ErrOwnerOperationConflict)
			require.Zero(t, vault.records)
			if action == "password" {
				invalid = cmd
				invalid.NewPassword = "short"
				_, err = h.security.Apply(ctx, id, invalid)
				require.ErrorIs(t, err, service.ErrNewPassword)
				require.Zero(t, vault.records)
			}
			result, err := h.security.Apply(ctx, id, cmd)
			require.NoError(t, err)
			require.True(t, result.Success)
			require.Equal(t, 1, vault.records)
			u, err := h.repo.AdminUser.GetByID(ctx, id)
			require.NoError(t, err)
			if action == "password" {
				require.NoError(t, bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(cmd.NewPassword)))
			}
			p, err := reader.ReadSessionPolicy(ctx)
			require.NoError(t, err)
			require.False(t, p.Hold)
			// Use fresh trusted actor context, since revoke-all deliberately revoked the
			// prior session. This fixture proves current SQL auth, not real owner recovery.
			ctx = actor.WithContext(context.Background(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(id), Role: "admin"})
			cmd = securityCommand(t, h, ctx, id, action)
			if action == "password" {
				cmd.Password = cmd.NewPassword
			}
			vault.before = nil
			vault.outage = true
			_, err = h.security.Apply(ctx, id, cmd)
			require.ErrorIs(t, err, recovery.ErrSecurityPending)
			p, err = reader.ReadSessionPolicy(ctx)
			require.NoError(t, err)
			require.True(t, p.Hold)
			require.Equal(t, epoch, p.Epoch)
			var holds int
			require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='security_emergency_hold'`).Scan(&holds))
			require.Equal(t, 1, holds)
			var barriers int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM session_barriers WHERE kind='admin' AND subject=$1`, strconv.Itoa(id)).Scan(&barriers))
			require.Equal(t, 1, barriers)
		})
	}
}
func TestRestrictiveAdminSQLUnknownLocalCommitRetainsIntentAndHold(t *testing.T) {
	_, h, ctx, id := restrictiveSecurityLab(t)
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	epoch := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,$2,1)`, epoch, time.Now().Add(-time.Minute))
	require.NoError(t, err)
	skew := time.Second
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	local, err := recovery.NewLocalStore(filepath.Join(t.TempDir(), "vault"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = local.Close() })
	vault := &restrictiveVault{LocalStore: local}
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	require.NoError(t, err)
	sealer, err := recovery.NewSealer(&key.PublicKey, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	guard, err := recovery.NewGuard(sealer, vault, "VAULT-01")
	require.NoError(t, err)
	journal, err := recovery.NewSecurityJournal(guard, func(context.Context, recovery.SecurityIntent) error { return nil }, time.Now)
	require.NoError(t, err)
	h.security, err = h.security.WithR1Restrictions(&service.AdminRestrictions{Journal: journal, Emergency: reader.EmergencySecurity})
	require.NoError(t, err)
	_, err = h.repo.DB().Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_restrictive_fault CHECK(resource<>'staff_security') NOT VALID`)
	require.NoError(t, err)
	cmd := securityCommand(t, h, ctx, id, "password")
	_, err = h.security.Apply(ctx, id, cmd)
	require.ErrorIs(t, err, recovery.ErrSecurityResolution)
	require.Equal(t, 1, vault.records)
	u, err := h.repo.AdminUser.GetByID(ctx, id)
	require.NoError(t, err)
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(cmd.Password)))
	p, err := reader.ReadSessionPolicy(ctx)
	require.NoError(t, err)
	require.True(t, p.Hold)
}

func restrictiveSecurityLab(t *testing.T) (*sql.DB, *Handler, context.Context, int) {
	t.Helper()
	db := testutil.Postgres(t)
	repo := repository.New(db)
	hash, err := bcrypt.GenerateFromPassword([]byte("unchanged-password-fixture"), bcrypt.MinCost)
	require.NoError(t, err)
	a := &repository.AdminUser{Login: "restrictive-fixture", PasswordHash: string(hash), Role: "admin", Name: "Synthetic"}
	require.NoError(t, repo.AdminUser.Create(t.Context(), a))
	h := &Handler{repo: repo, security: service.NewAdminSecurityService(repo, repo.AdminUser, nil)}
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(a.ID), Role: a.Role})
	return db, h, ctx, a.ID
}
