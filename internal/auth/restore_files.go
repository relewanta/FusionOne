package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type restoreFileClaims struct {
	RestoreEpoch string `json:"restore_epoch"`
	jwt.RegisteredClaims
}

func restoreFileKey(secret, epoch string) []byte {
	mac := hmac.New(sha256.New, fileDownloadKey(secret))
	mac.Write([]byte("restore-file/v1/" + epoch))
	return mac.Sum(nil)
}
func (p RestoreSessionPolicy) IssueFileDownload(secret, id string, now time.Time) (string, error) {
	if !p.ready(now) || len(secret) < 32 || id == "" {
		return "", ErrRestoreSession
	}
	c := restoreFileClaims{RestoreEpoch: p.Epoch, RegisteredClaims: jwt.RegisteredClaims{Issuer: "kalitka-support", Subject: id, Audience: jwt.ClaimStrings{"file-download"}, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(FileDownloadTTL)), ID: uuid.NewString()}}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(restoreFileKey(secret, p.Epoch))
}
func (p RestoreSessionPolicy) ValidateFileDownload(secret, id, raw string, now time.Time) error {
	if !p.ready(now) || len(secret) < 32 || id == "" || len(raw) > 2048 {
		return ErrRestoreSession
	}
	c := &restoreFileClaims{}
	token, err := jwt.ParseWithClaims(raw, c, func(*jwt.Token) (any, error) { return restoreFileKey(secret, p.Epoch), nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithIssuer("kalitka-support"), jwt.WithAudience("file-download"), jwt.WithSubject(id), jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil || !token.Valid || c.RestoreEpoch != p.Epoch || c.IssuedAt == nil || c.ExpiresAt.Sub(c.IssuedAt.Time) > FileDownloadTTL || c.IssuedAt.Time.Before(p.CompletedAt) {
		return ErrRestoreSession
	}
	return nil
}
