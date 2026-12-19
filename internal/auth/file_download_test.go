package auth

import (
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestFileDownloadScopeExpiryAndSessionSeparation(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	token, err := GenerateFileDownload("test-only", "one", now)
	require.NoError(t, err)
	require.NoError(t, ValidateFileDownload("test-only", "one", token, now.Add(time.Minute)))
	require.Error(t, ValidateFileDownload("test-only", "two", token, now))
	require.Error(t, ValidateFileDownload("wrong", "one", token, now))
	require.Error(t, ValidateFileDownload("test-only", "one", token, now.Add(FileDownloadTTL)))
	require.Error(t, ValidateFileDownload("test-only", "one", token, now.Add(-time.Second)))
	_, err = ValidateJWT(token, "test-only")
	require.Error(t, err)
	_, err = ValidateUserJWT(token, "test-only")
	require.Error(t, err)
	login, err := GenerateJWT("test-only", 1, "admin", "admin")
	require.NoError(t, err)
	require.Error(t, ValidateFileDownload("test-only", "one", login, now))
	_, err = GenerateFileDownload("", "one", now)
	require.Error(t, err)
	long, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Issuer: "kalitka-support", Subject: "one", Audience: jwt.ClaimStrings{"file-download"}, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour))}).SignedString(fileDownloadKey("test-only"))
	require.NoError(t, err)
	require.Error(t, ValidateFileDownload("test-only", "one", long, now))
}
