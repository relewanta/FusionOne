package auth

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

var ErrRestoreSession = errors.New("restore_session_unavailable")

// RestoreSessionPolicy must come from current trusted server recovery state,
// never a token, restored Redis, or client input. Missing/held/uncertain state
// closes every operation. This primitive does not perform or approve recovery.
// Runtime binding, external intent replay and all-consumer enforcement are T093.
type RestoreSessionPolicy struct {
	Epoch            string
	CompletedAt      time.Time
	Hold             bool
	AllowedClockSkew time.Duration
	ClockSkewKnown   bool
}

func (p RestoreSessionPolicy) ready(now time.Time) bool {
	id, err := uuid.Parse(p.Epoch)
	return err == nil && id != uuid.Nil && id.String() == p.Epoch && !p.Hold && !p.CompletedAt.IsZero() && !now.IsZero() && !now.Before(p.CompletedAt) && p.ClockSkewKnown && p.AllowedClockSkew >= 0 && !p.CompletedAt.Add(p.AllowedClockSkew).Before(p.CompletedAt)
}

// Available checks trusted recovery state before any sessionless ingress too.
func (p RestoreSessionPolicy) Available(now time.Time) error {
	if !p.ready(now) {
		return ErrRestoreSession
	}
	return nil
}

// Strictly later than completion+skew excludes a pre-restore assertion that
// used its allowed future clock skew. Equality is unsafe, not a fresh exchange.
func (p RestoreSessionPolicy) TelegramFresh(authDate, now time.Time) error {
	if !p.ready(now) || authDate.IsZero() || !authDate.After(p.CompletedAt.Add(p.AllowedClockSkew)) || authDate.After(now) {
		return ErrRestoreSession
	}
	return nil
}

func (p RestoreSessionPolicy) claims(now time.Time, ttl time.Duration) (jwt.RegisteredClaims, error) {
	if !p.ready(now) || ttl <= 0 || !now.Add(ttl).After(now) {
		return jwt.RegisteredClaims{}, ErrRestoreSession
	}
	return jwt.RegisteredClaims{ID: uuid.NewString(), IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(ttl))}, nil
}

func (p RestoreSessionPolicy) IssueAdmin(secret string, id int, login, role string, now time.Time, ttl time.Duration) (string, error) {
	return p.IssueAdminWithLocalPasswordOnly(secret, id, login, role, now, ttl, false)
}

func (p RestoreSessionPolicy) IssueAdminWithLocalPasswordOnly(secret string, id int, login, role string, now time.Time, ttl time.Duration, localPasswordOnly bool) (string, error) {
	claims, err := p.claims(now, ttl)
	if err != nil || len(secret) < 32 || id <= 0 || login == "" || (role != "admin" && role != "moderator") {
		return "", ErrRestoreSession
	}
	c := AdminClaims{RestoreEpoch: p.Epoch, IssuedAtNanos: now.UnixNano(), ID: id, Login: login, Role: role, LocalPasswordOnly: localPasswordOnly, RegisteredClaims: claims}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(secret))
}

// IssueAdminMFASetup creates a short-lived, epoch-bound token whose use is
// restricted by R1 ingress to the current user's MFA enrollment endpoints.
func (p RestoreSessionPolicy) IssueAdminMFASetup(secret string, id int, login, role string, now time.Time) (string, error) {
	claims, err := p.claims(now, 10*time.Minute)
	if err != nil || len(secret) < 32 || id <= 0 || login == "" || (role != "admin" && role != "moderator") {
		return "", ErrRestoreSession
	}
	c := AdminClaims{RestoreEpoch: p.Epoch, IssuedAtNanos: now.UnixNano(), ID: id, Login: login, Role: role, MFASetupOnly: true, RegisteredClaims: claims}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(secret))
}

func (p RestoreSessionPolicy) IssueUser(secret string, id uuid.UUID, email string, now time.Time, ttl time.Duration) (string, error) {
	claims, err := p.claims(now, ttl)
	if err != nil || len(secret) < 32 || id == uuid.Nil {
		return "", ErrRestoreSession
	}
	c := UserClaims{RestoreEpoch: p.Epoch, IssuedAtNanos: now.UnixNano(), UserID: id, Email: email, RegisteredClaims: claims}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(secret))
}

// The assertion must already have passed signature/TTL/user binding checks.
// The family stays a digest, never the raw assertion; expiry is assertion-based.
func (p RestoreSessionPolicy) IssueMiniApp(secret string, id uuid.UUID, family string, authDate, now time.Time, ttl time.Duration) (string, error) {
	if p.TelegramFresh(authDate, now) != nil || ttl <= 0 || !authDate.Add(ttl).After(now) {
		return "", ErrRestoreSession
	}
	token, err := GenerateMiniAppJWT(secret, id, family, authDate, authDate.Add(ttl))
	if err != nil {
		return "", ErrRestoreSession
	}
	c, err := ValidateUserJWTAt(token, secret, now)
	if err != nil {
		return "", ErrRestoreSession
	}
	c.RestoreEpoch = p.Epoch
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(secret))
}

func (p RestoreSessionPolicy) ValidateAdmin(token, secret string, now time.Time) (*AdminClaims, error) {
	if !p.ready(now) || len(secret) < 32 {
		return nil, ErrRestoreSession
	}
	parsed, err := jwt.ParseWithClaims(token, &AdminClaims{}, func(*jwt.Token) (interface{}, error) { return []byte(secret), nil }, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired(), jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil || !parsed.Valid {
		return nil, ErrRestoreSession
	}
	c, ok := parsed.Claims.(*AdminClaims)
	if !ok || c.RestoreEpoch != p.Epoch || c.SessionIssuedAt().IsZero() || c.SessionIssuedAt().Before(p.CompletedAt) || c.SessionIssuedAt().After(now) {
		return nil, ErrRestoreSession
	}
	return c, nil
}

func (p RestoreSessionPolicy) ValidateUser(token, secret string, now time.Time) (*UserClaims, error) {
	if !p.ready(now) || len(secret) < 32 {
		return nil, ErrRestoreSession
	}
	c, err := ValidateUserJWTAt(token, secret, now)
	if err != nil || c.RestoreEpoch != p.Epoch || c.SessionIssuedAt().IsZero() || c.SessionIssuedAt().Before(p.CompletedAt) || c.SessionIssuedAt().After(now) {
		return nil, ErrRestoreSession
	}
	if c.SessionFamily != "" && p.TelegramFresh(c.SessionIssuedAt(), now) != nil {
		return nil, ErrRestoreSession
	}
	return c, nil
}
