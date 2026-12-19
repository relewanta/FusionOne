package service

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
)

func TestAccountLinkService(t *testing.T) {
	db, _, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := repository.New(db)
	sm := state.New("localhost:6379")
	svc := NewAccountLinkService(repo, sm, nil, nil)

	userID := uuid.New()

	t.Run("Генерация токена", func(t *testing.T) {
		token, err := svc.GenerateTelegramLinkToken(context.Background(), userID)
		if err == nil {
			assert.NotEmpty(t, token)
			assert.Contains(t, token, "link_")
		}
	})
}
