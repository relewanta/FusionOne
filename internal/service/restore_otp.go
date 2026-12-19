package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"time"

	"remnawave-fusion/internal/auth"
)

type RestoreOTPSource interface {
	ReadSessionPolicy(context.Context) (auth.RestoreSessionPolicy, error)
}

// RestoreOTP is an explicit candidate challenge service, not a legacy AuthService
// replacement. Verify returns the verified epoch; an issuer MUST reread current
// policy and match that epoch immediately before minting a bound session.
// Old restored Redis keys are never session or challenge authority.
type RestoreOTP struct {
	service *AuthService
	source  RestoreOTPSource
	now     func() time.Time
}

func NewRestoreOTP(s *AuthService, source RestoreOTPSource, now func() time.Time) (*RestoreOTP, error) {
	if s == nil || s.state == nil || s.state.Client() == nil || s.notif == nil || source == nil || now == nil {
		return nil, auth.ErrRestoreSession
	}
	return &RestoreOTP{service: s, source: source, now: now}, nil
}
func (s *RestoreOTP) policy(ctx context.Context) (auth.RestoreSessionPolicy, error) {
	if s == nil {
		return auth.RestoreSessionPolicy{}, auth.ErrRestoreSession
	}
	p, err := s.source.ReadSessionPolicy(ctx)
	if err != nil || p.Available(s.now()) != nil {
		return auth.RestoreSessionPolicy{}, auth.ErrRestoreSession
	}
	return p, nil
}
func restoreOTPKeys(epoch, email string) (string, string) {
	return "otp:r1:" + epoch + ":" + email, "otp_attempts:r1:" + epoch + ":" + email
}
func (s *RestoreOTP) Send(ctx context.Context, email string) error {
	p, err := s.policy(ctx)
	if err != nil {
		return err
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return auth.ErrRestoreSession
	}
	code := fmt.Sprintf("%06d", n.Int64())
	key, _ := restoreOTPKeys(p.Epoch, email)
	if err = s.service.state.Client().Set(ctx, key, code, 10*time.Minute).Err(); err != nil {
		return auth.ErrRestoreSession
	}
	// The notifier is the same configured port; tests only use a local capture.
	return s.service.notif.SendOTP(ctx, email, code)
}
func (s *RestoreOTP) Verify(ctx context.Context, email, code string) (string, error) {
	p, err := s.policy(ctx)
	if err != nil {
		return "", err
	}
	key, attempts := restoreOTPKeys(p.Epoch, email)
	ok, err := s.service.verifyOTPKeys(ctx, email, code, key, attempts)
	if err != nil || !ok {
		return "", auth.ErrRestoreSession
	}
	current, err := s.policy(ctx)
	if err != nil || current.Epoch != p.Epoch {
		return "", auth.ErrRestoreSession
	}
	return p.Epoch, nil
}
