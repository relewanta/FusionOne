package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"time"
)

const FileDownloadTTL = 5 * time.Minute

// Native download managers have no WebView cookies. Derive a separate key so
// a short-lived, file-scoped capability cannot be used as a login token.
func fileDownloadKey(secret string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("kalitka/support-file-download/v1"))
	return mac.Sum(nil)
}
func GenerateFileDownload(secret, fileID string, now time.Time) (string, error) {
	if secret == "" || fileID == "" {
		return "", fmt.Errorf("file download signing unavailable")
	}
	claims := jwt.RegisteredClaims{
		Issuer: "kalitka-support", Subject: fileID, Audience: jwt.ClaimStrings{"file-download"},
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(FileDownloadTTL)), ID: uuid.NewString(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(fileDownloadKey(secret))
}
func ValidateFileDownload(secret, fileID, raw string, now time.Time) error {
	if secret == "" || fileID == "" || len(raw) > 2048 {
		return fmt.Errorf("invalid file download")
	}
	claims := &jwt.RegisteredClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return fileDownloadKey(secret), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithIssuedAt(),
		jwt.WithIssuer("kalitka-support"), jwt.WithAudience("file-download"), jwt.WithSubject(fileID), jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil || !token.Valid || claims.IssuedAt == nil || claims.ExpiresAt.Sub(claims.IssuedAt.Time) > FileDownloadTTL {
		return fmt.Errorf("invalid or expired file download")
	}
	return nil
}
