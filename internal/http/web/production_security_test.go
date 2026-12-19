package web

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/repository"
)

type unavailableSessionUser struct {
	repository.UserRepository
	err          error
	emailLookups int
}

func (users *unavailableSessionUser) GetByID(context.Context, uuid.UUID) (*repository.User, error) {
	return nil, users.err
}

func (users *unavailableSessionUser) GetByEmail(context.Context, string) (*repository.User, error) {
	users.emailLookups++
	return &repository.User{ID: uuid.New()}, nil
}

func TestSessionCannotSwitchAccountsThroughEmailFallback(t *testing.T) {
	for _, lookupError := range []error{sql.ErrNoRows, errors.New("database unavailable")} {
		users := &unavailableSessionUser{err: lookupError}
		h := &Handler{repo: &repository.Repository{User: users}}
		id, err := h.resolveUserID(context.Background(), &auth.UserClaims{UserID: uuid.New(), Email: "reassigned@example.test"})
		require.Error(t, err)
		require.Equal(t, uuid.Nil, id)
		require.Zero(t, users.emailLookups)
	}
}
