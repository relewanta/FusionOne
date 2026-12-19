package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
)

func TestSnapshotAdminRestrictionRetainsAuthAndRevisionValidation(t *testing.T) {
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	s := &AdminSecurityService{now: func() time.Time { return now }, restrictions: &AdminRestrictions{SnapshotRestore: true}}
	a := &repository.AdminUser{ID: 1, Login: "owner", Role: "admin", PasswordHash: "existing", CreatedAt: now}
	ctx := actor.WithContext(context.Background(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "1", Role: "admin"})
	c := AdminSecurityCommand{Action: "password", NewPassword: "new-valid-password", ExpectedRevision: "v1:123:existing"}
	i, err := s.recordAdminRestriction(ctx, a, c)
	require.NoError(t, err)
	require.Equal(t, "password_change", i.Kind)
	require.EqualValues(t, 124, i.Revision)
	_, err = s.recordAdminRestriction(context.Background(), a, c)
	require.Error(t, err)
	c.ExpectedRevision = "stale"
	_, err = s.recordAdminRestriction(ctx, a, c)
	require.Error(t, err)
	c.ExpectedRevision = "v1:123:existing"
	c.NewPassword = "short"
	_, err = s.recordAdminRestriction(ctx, a, c)
	require.ErrorIs(t, err, ErrNewPassword)
}
