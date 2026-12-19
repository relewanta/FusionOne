package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"os"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
	"testing"
	"time"
)

type r1LinkUsers struct {
	repository.UserRepository
	existing uuid.UUID
	linked   bool
}

func (r *r1LinkUsers) GetByEmail(context.Context, string) (*repository.User, error) {
	if r.existing == uuid.Nil {
		return nil, sql.ErrNoRows
	}
	return &repository.User{ID: r.existing}, nil
}
func (r *r1LinkUsers) LinkEmail(context.Context, uuid.UUID, string) error {
	r.linked = true
	return nil
}
func TestR1AccountLinkSafeIdentityAndConflictPolicy(t *testing.T) {
	primary := uuid.New()
	users := &r1LinkUsers{}
	s := NewAccountLinkService(&repository.Repository{User: users}, nil, nil, nil)
	_, err := s.ProcessEmailLink(context.Background(), primary, "fixture@example.test")
	require.NoError(t, err)
	require.True(t, users.linked)
	users.linked = false
	users.existing = primary
	_, err = s.ProcessEmailLink(context.Background(), primary, "fixture@example.test")
	require.NoError(t, err)
	require.False(t, users.linked)
	users.existing = uuid.New()
	_, err = s.ProcessEmailLink(context.Background(), primary, "fixture@example.test")
	require.ErrorIs(t, err, repository.ErrIdentityConflict)
	require.Contains(t, err.Error(), "поддержку")
	require.False(t, users.linked)
}
func linkRows(t *testing.T, db *sql.DB, a, b uuid.UUID) []byte {
	t.Helper()
	var raw []byte
	require.NoError(t, db.QueryRow(`SELECT jsonb_agg(to_jsonb(u) ORDER BY id) FROM users u WHERE id IN ($1,$2)`, a, b).Scan(&raw))
	require.True(t, json.Valid(raw))
	return raw
}
func TestR1AccountLinkSQLExpiredPrimaryNeverAcquiresActiveSecondary(t *testing.T) {
	db, repo, _, _, _, _, primary, month, year := promoFixture(t)
	ctx := context.Background()
	secondary, err := repo.User.EnsureUserEmail(ctx, uuid.NewString()+"@example.test")
	require.NoError(t, err)
	now := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	_, err = db.Exec(`UPDATE users SET tariff_id=$2,expire_at=$3,devices_count=3 WHERE id=$1`, primary, month, now.Add(-24*time.Hour))
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE users SET tariff_id=$2,expire_at=$3,devices_count=5 WHERE id=$1`, secondary.ID, year, now.Add(30*24*time.Hour))
	require.NoError(t, err)
	before := linkRows(t, db, primary, secondary.ID)
	s := NewAccountLinkService(repo, nil, nil, nil)
	_, err = s.ProcessEmailLink(ctx, primary, secondary.Email.String)
	require.ErrorIs(t, err, repository.ErrIdentityConflict)
	require.JSONEq(t, string(before), string(linkRows(t, db, primary, secondary.ID)))
}
func TestR1AccountLinkSQLTelegramConflictPreservesBothAccountsAndToken(t *testing.T) {
	if os.Getenv("INTEGRATION_REDIS_ADDR") == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set; requires owned integration fixture")
	}
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr, "isolated Redis required")
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	primary, err := repo.User.EnsureUserEmail(ctx, uuid.NewString()+"@example.test")
	require.NoError(t, err)
	secondary, err := repo.User.EnsureUserTelegram(ctx, 991234567, "fixture")
	require.NoError(t, err)
	before := linkRows(t, db, primary.ID, secondary.ID)
	s := NewAccountLinkService(repo, sm, nil, nil)
	token, err := s.GenerateTelegramLinkToken(ctx, primary.ID)
	require.NoError(t, err)
	t.Cleanup(func() { sm.Client().Del(ctx, "tg_link:"+token) })
	_, err = s.ProcessTelegramLink(ctx, token, 991234567, "fixture")
	require.ErrorIs(t, err, repository.ErrIdentityConflict)
	require.JSONEq(t, string(before), string(linkRows(t, db, primary.ID, secondary.ID)))
	require.EqualValues(t, 1, sm.Client().Exists(ctx, "tg_link:"+token).Val(), "failed/conflicting link does not destroy the owner's short-lived proof")
}
