package auth

import (
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestTOTPAndSecretProtection(t *testing.T) {
	// RFC 6238 SHA1 reference secret and time; this interface uses six digits.
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	code, err := TOTP(secret, 1)
	require.NoError(t, err)
	require.Equal(t, "287082", code)
	counter, ok := ValidateTOTP(secret, code, time.Unix(59, 0))
	require.True(t, ok)
	require.Equal(t, int64(1), counter)
	_, ok = ValidateTOTP(secret, "bad", time.Unix(59, 0))
	require.False(t, ok)
	encrypted, err := EncryptSecret(secret, "strong-test-key")
	require.NoError(t, err)
	require.NotContains(t, encrypted, secret)
	decoded, err := DecryptSecret(encrypted, "strong-test-key")
	require.NoError(t, err)
	require.Equal(t, secret, decoded)
	_, err = DecryptSecret(encrypted, "wrong-key")
	require.Error(t, err)
}
