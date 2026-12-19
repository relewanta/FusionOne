package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJWTAuth(t *testing.T) {
	secret := "test-super-secret-key"

	t.Run("Успешная генерация и валидация JWT токена", func(t *testing.T) {
		token, err := GenerateJWT(secret, 1, "admin", "admin")
		require.NoError(t, err)
		assert.NotEmpty(t, token)

		claims, err := ValidateJWT(token, secret)
		assert.NoError(t, err)
		assert.Equal(t, 1, claims.ID)
		assert.Equal(t, "admin", claims.Login)
		assert.Equal(t, "admin", claims.Role)
	})

	t.Run("Отказ валидации при неверном секрете", func(t *testing.T) {
		token, err := GenerateJWT(secret, 1, "admin", "admin")
		require.NoError(t, err)

		_, err = ValidateJWT(token, "wrong-secret-key")
		assert.Error(t, err)
	})

	t.Run("Отказ валидации битого токена", func(t *testing.T) {
		_, err := ValidateJWT("invalid.jwt.token", secret)
		assert.Error(t, err)
	})
}
