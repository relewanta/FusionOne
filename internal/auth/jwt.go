package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type AdminClaims struct {
	RestoreEpoch      string `json:"restore_epoch,omitempty"`
	IssuedAtNanos     int64  `json:"issued_at_ns"`
	ID                int    `json:"id"`
	Login             string `json:"login"`
	Role              string `json:"role"`
	LocalPasswordOnly bool   `json:"local_password_only,omitempty"`
	MFASetupOnly      bool   `json:"mfa_setup_only,omitempty"`
	jwt.RegisteredClaims
}

type UserClaims struct {
	RestoreEpoch  string    `json:"restore_epoch,omitempty"`
	SessionFamily string    `json:"session_family,omitempty"`
	IssuedAtNanos int64     `json:"issued_at_ns"`
	UserID        uuid.UUID `json:"user_id"`
	Email         string    `json:"email"`
	jwt.RegisteredClaims
}

func GenerateJWT(secret string, id int, login, role string) (string, error) {
	return GenerateAdminJWT(secret, id, login, role, false)
}

func GenerateAdminJWT(secret string, id int, login, role string, localPasswordOnly bool) (string, error) {
	claims := AdminClaims{
		IssuedAtNanos:     time.Now().UnixNano(),
		ID:                id,
		Login:             login,
		Role:              role,
		LocalPasswordOnly: localPasswordOnly,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(24 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func ValidateJWT(tokenStr, secret string) (*AdminClaims, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &AdminClaims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())
	if err != nil || !token.Valid {
		return nil, fmt.Errorf("invalid token")
	}
	if claims, ok := token.Claims.(*AdminClaims); ok {
		return claims, nil
	}
	return nil, fmt.Errorf("invalid token claims")
}

func GenerateUserJWT(secret string, id uuid.UUID, email string) (string, error) {
	claims := UserClaims{
		IssuedAtNanos: time.Now().UnixNano(),
		UserID:        id,
		Email:         email,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(7 * 24 * time.Hour)), // Токен юзера живет неделю
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func ValidateUserJWT(tokenStr, secret string) (*UserClaims, error) {
	return ValidateUserJWTAt(tokenStr, secret, time.Now())
}

func ValidateUserJWTAt(tokenStr, secret string, now time.Time) (*UserClaims, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &UserClaims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired(), jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil || !token.Valid {
		return nil, fmt.Errorf("invalid token")
	}
	if claims, ok := token.Claims.(*UserClaims); ok {
		return claims, nil
	}
	return nil, fmt.Errorf("invalid token claims")
}

func (c *AdminClaims) SessionIssuedAt() time.Time {
	if c.IssuedAtNanos > 0 {
		return time.Unix(0, c.IssuedAtNanos)
	}
	if c.IssuedAt != nil {
		return c.IssuedAt.Time
	}
	return time.Time{}
}
func (c *UserClaims) SessionIssuedAt() time.Time {
	if c.IssuedAtNanos > 0 {
		return time.Unix(0, c.IssuedAtNanos)
	}
	if c.IssuedAt != nil {
		return c.IssuedAt.Time
	}
	return time.Time{}
}

// GenerateMiniAppJWT fixes claims to the verified assertion and trusted profile.
// Under that unchanged profile, reload never moves issued-at/expiry/token hash.
// No email claim is needed for this Telegram-owned session.
func GenerateMiniAppJWT(secret string, id uuid.UUID, family string, issued, expires time.Time) (string, error) {
	if len(secret) < 32 || id == uuid.Nil || len(family) != 64 || issued.IsZero() || !expires.After(issued) {
		return "", fmt.Errorf("invalid Mini App session terms")
	}
	digest := sha256.Sum256([]byte("fusion/miniapp/v1/" + id.String() + "/" + family))
	claims := UserClaims{IssuedAtNanos: issued.UnixNano(), UserID: id, SessionFamily: family, RegisteredClaims: jwt.RegisteredClaims{ID: hex.EncodeToString(digest[:]), IssuedAt: jwt.NewNumericDate(issued), ExpiresAt: jwt.NewNumericDate(expires)}}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}
