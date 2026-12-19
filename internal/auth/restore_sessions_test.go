package auth

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestRestoreSessionsRejectLegacySameKeysAndRepeatedRestore(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	p := RestoreSessionPolicy{Epoch: uuid.NewString(), CompletedAt: now.Add(-time.Minute), ClockSkewKnown: true, AllowedClockSkew: time.Second}
	secret := "synthetic-restore-session-test-secret"
	id := uuid.New()
	legacyAdmin, err := GenerateJWT(secret, 1, "owner", "admin")
	require.NoError(t, err)
	legacyUser, err := GenerateUserJWT(secret, id, "")
	require.NoError(t, err)
	_, err = p.ValidateAdmin(legacyAdmin, secret, now)
	require.ErrorIs(t, err, ErrRestoreSession)
	_, err = p.ValidateUser(legacyUser, secret, now)
	require.ErrorIs(t, err, ErrRestoreSession)
	admin, err := p.IssueAdmin(secret, 1, "owner", "admin", now, time.Hour)
	require.NoError(t, err)
	user, err := p.IssueUser(secret, id, "fixture@example.test", now, time.Hour)
	require.NoError(t, err)
	for i := 0; i < 2; i++ { // Ordinary restart/reload with unchanged policy preserves tokens.
		c, e := p.ValidateAdmin(admin, secret, now)
		require.NoError(t, e)
		require.Equal(t, p.Epoch, c.RestoreEpoch)
		u, e := p.ValidateUser(user, secret, now)
		require.NoError(t, e)
		require.Equal(t, id, u.UserID)
	}
	_, err = p.ValidateAdmin(admin, secret+"wrong", now)
	require.ErrorIs(t, err, ErrRestoreSession)
	_, err = p.ValidateUser(user, secret, now.Add(time.Hour))
	require.ErrorIs(t, err, ErrRestoreSession)
	for i := 0; i < 2; i++ {
		next := p
		next.Epoch = uuid.NewString()
		next.CompletedAt = now
		_, err = next.ValidateAdmin(admin, secret, now)
		require.ErrorIs(t, err, ErrRestoreSession)
		_, err = next.ValidateUser(user, secret, now)
		require.ErrorIs(t, err, ErrRestoreSession)
		p = next
	}
}
func TestRestoreSessionsTelegramStrictSkewBoundariesAndFamily(t *testing.T) {
	completed := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	p := RestoreSessionPolicy{Epoch: uuid.NewString(), CompletedAt: completed, ClockSkewKnown: true, AllowedClockSkew: 5 * time.Second}
	now := completed.Add(time.Minute)
	for _, date := range []time.Time{completed.Add(-time.Second), completed, completed.Add(5 * time.Second), now.Add(time.Second)} {
		require.ErrorIs(t, p.TelegramFresh(date, now), ErrRestoreSession)
	}
	require.NoError(t, p.TelegramFresh(completed.Add(5*time.Second+time.Nanosecond), now))
	require.NoError(t, p.TelegramFresh(now, now))
	id := uuid.New()
	family := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	token, err := p.IssueMiniApp("synthetic-miniapp-restore-session-key", id, family, completed.Add(6*time.Second), now, time.Hour)
	require.NoError(t, err)
	c, err := p.ValidateUser(token, "synthetic-miniapp-restore-session-key", now)
	require.NoError(t, err)
	require.Equal(t, family, c.SessionFamily)
	require.Equal(t, completed.Add(6*time.Second+time.Hour), c.ExpiresAt.Time.UTC())
	_, err = p.IssueMiniApp("synthetic-miniapp-restore-session-key", id, family, completed.Add(5*time.Second), now, time.Hour)
	require.ErrorIs(t, err, ErrRestoreSession)
	_, err = p.IssueMiniApp("synthetic-miniapp-restore-session-key", id, family, now, now, 0)
	require.ErrorIs(t, err, ErrRestoreSession)
	_, err = p.IssueMiniApp("synthetic-miniapp-restore-session-key", id, "bad-family", now, now, time.Hour)
	require.ErrorIs(t, err, ErrRestoreSession)
}

func TestRestoreSessionMFASetupTokenIsShortEpochBoundAndRoleBound(t *testing.T) {
	now := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	p := RestoreSessionPolicy{Epoch: uuid.NewString(), CompletedAt: now.Add(-time.Minute), ClockSkewKnown: true}
	secret := "synthetic-mfa-setup-session-secret"
	token, err := p.IssueAdminMFASetup(secret, 7, "helper", "moderator", now)
	require.NoError(t, err)
	claims, err := p.ValidateAdmin(token, secret, now)
	require.NoError(t, err)
	require.True(t, claims.MFASetupOnly)
	require.Equal(t, "moderator", claims.Role)
	require.WithinDuration(t, now.Add(10*time.Minute), claims.ExpiresAt.Time, time.Second)
	_, err = p.ValidateAdmin(token, secret, now.Add(10*time.Minute))
	require.ErrorIs(t, err, ErrRestoreSession)
	for _, role := range []string{"support", "disabled", ""} {
		_, err = p.IssueAdminMFASetup(secret, 7, "helper", role, now)
		require.ErrorIs(t, err, ErrRestoreSession)
	}
}
func TestRestoreSessionsMissingHeldUncertainTimeFailClosed(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	p := RestoreSessionPolicy{Epoch: uuid.NewString(), CompletedAt: now.Add(-time.Minute), ClockSkewKnown: true}
	for _, state := range []RestoreSessionPolicy{{}, {Epoch: p.Epoch}, {Epoch: uuid.Nil.String(), CompletedAt: p.CompletedAt}, {Epoch: "invalid", CompletedAt: p.CompletedAt}, {Epoch: p.Epoch, CompletedAt: p.CompletedAt, Hold: true}, {Epoch: p.Epoch, CompletedAt: now.Add(time.Second)}, {Epoch: p.Epoch, CompletedAt: p.CompletedAt, AllowedClockSkew: -1}} {
		_, err := state.IssueAdmin("key", 1, "owner", "admin", now, time.Hour)
		require.ErrorIs(t, err, ErrRestoreSession)
		_, err = state.IssueUser("key", uuid.New(), "", now, time.Hour)
		require.ErrorIs(t, err, ErrRestoreSession)
		_, err = state.ValidateUser("opaque", "key", now)
		require.ErrorIs(t, err, ErrRestoreSession)
		require.ErrorIs(t, state.TelegramFresh(now, now), ErrRestoreSession)
	}
	_, err := p.IssueAdmin("key", 1, "owner", "admin", time.Time{}, time.Hour)
	require.ErrorIs(t, err, ErrRestoreSession)
	_, err = p.IssueUser("key", uuid.New(), "", now, 0)
	require.ErrorIs(t, err, ErrRestoreSession)
}
