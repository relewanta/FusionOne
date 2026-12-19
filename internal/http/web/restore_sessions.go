package web

import (
	"context"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/service"
)

type RestoreOTPPort interface {
	Send(context.Context, string) error
	Verify(context.Context, string, string) (string, error)
}

// Explicit candidate binding. The entire ingress must also use the current
// epoch gate; this constructor does not install it or approve recovery. Until
// their migration, Mini/link entrypoints close instead of issuing legacy auth.
func (h *Handler) WithR1RestoreSessions(source service.RestoreOTPSource, otp RestoreOTPPort, now func() time.Time) (*Handler, error) {
	if h == nil || h.cfg == nil || len(h.cfg.JWTUserSecret) < 32 || source == nil || otp == nil || now == nil {
		return nil, auth.ErrRestoreSession
	}
	clone := *h
	clone.r1Sessions = source
	clone.r1OTP = otp
	clone.authNow = now
	return &clone, nil
}
func (h *Handler) currentRestorePolicy(ctx context.Context) (auth.RestoreSessionPolicy, error) {
	p, err := h.r1Sessions.ReadSessionPolicy(ctx)
	if err != nil || p.Available(h.authNow()) != nil {
		return auth.RestoreSessionPolicy{}, auth.ErrRestoreSession
	}
	return p, nil
}
func (h *Handler) restorePolicy(ctx context.Context, epoch string) (auth.RestoreSessionPolicy, error) {
	p, err := h.currentRestorePolicy(ctx)
	if err != nil || p.Epoch != epoch {
		return auth.RestoreSessionPolicy{}, auth.ErrRestoreSession
	}
	return p, nil
}
func (h *Handler) sendSessionOTP(ctx context.Context, email string) error {
	if h.r1Sessions != nil {
		return h.r1OTP.Send(ctx, email)
	}
	return h.services.Auth.SendOTP(ctx, email)
}
func (h *Handler) verifySessionOTP(ctx context.Context, email, code string) (bool, string, error) {
	if h.r1Sessions != nil {
		epoch, err := h.r1OTP.Verify(ctx, email, code)
		return err == nil && epoch != "", epoch, err
	}
	ok, err := h.services.Auth.VerifyOTP(ctx, email, code)
	return ok, "", err
}
func (h *Handler) issueUserSession(ctx context.Context, id uuid.UUID, email, verifiedEpoch string) (string, error) {
	if h.r1Sessions == nil {
		return auth.GenerateUserJWT(h.cfg.JWTUserSecret, id, email)
	}
	denied, e := h.repo.SecurityDenied(ctx, "user", id.String())
	if e != nil || denied {
		return "", auth.ErrRestoreSession
	}
	p, err := h.restorePolicy(ctx, verifiedEpoch)
	if err != nil {
		return "", err
	}
	return p.IssueUser(h.cfg.JWTUserSecret, id, email, h.authNow(), 7*24*time.Hour)
}

func (h *Handler) WithR1SessionRevocations(revocations *service.SessionRevocations) (*Handler, error) {
	if h == nil || h.r1Sessions == nil || revocations == nil {
		return nil, auth.ErrRestoreSession
	}
	clone := *h
	clone.r1Revocations = revocations
	return &clone, nil
}
