package admin

import (
	"context"
	"time"

	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/service"
)

// Explicit candidate issuer binding, combined with the all-path epoch ingress
// gate. Existing password, current DB role and MFA checks are unchanged.
func (h *Handler) WithR1RestoreSessions(source service.RestoreOTPSource, now func() time.Time) (*Handler, error) {
	if h == nil || h.cfg == nil || len(h.cfg.JWTAdminSecret) < 32 || source == nil || now == nil {
		return nil, auth.ErrRestoreSession
	}
	clone := *h
	clone.r1Sessions = source
	clone.r1AuthNow = now
	if h.security != nil {
		var err error
		clone.security, err = h.security.WithClock(now)
		if err != nil {
			return nil, err
		}
	}
	return &clone, nil
}
func (h *Handler) currentRestorePolicy(ctx context.Context) (auth.RestoreSessionPolicy, error) {
	p, err := h.r1Sessions.ReadSessionPolicy(ctx)
	if err != nil || p.Available(h.r1AuthNow()) != nil {
		return auth.RestoreSessionPolicy{}, auth.ErrRestoreSession
	}
	return p, nil
}
func (h *Handler) issueAdminSession(ctx context.Context, id int, login, role, expectedEpoch string, localPasswordOnly bool) (string, error) {
	if h.r1Sessions != nil {
		denied, err := h.repo.AdminSecurityDenied(ctx, id)
		if err != nil || denied {
			return "", auth.ErrRestoreSession
		}
	}
	if h.r1Sessions == nil {
		return auth.GenerateAdminJWT(h.cfg.JWTAdminSecret, id, login, role, localPasswordOnly)
	}
	p, err := h.currentRestorePolicy(ctx)
	if err != nil || p.Epoch != expectedEpoch {
		return "", auth.ErrRestoreSession
	}
	return p.IssueAdminWithLocalPasswordOnly(h.cfg.JWTAdminSecret, id, login, role, h.r1AuthNow(), 24*time.Hour, localPasswordOnly)
}

func (h *Handler) issueAdminMFASetupSession(ctx context.Context, id int, login, role, expectedEpoch string) (string, error) {
	if h.r1Sessions == nil {
		return "", auth.ErrRestoreSession
	}
	p, err := h.currentRestorePolicy(ctx)
	if err != nil || p.Epoch != expectedEpoch {
		return "", auth.ErrRestoreSession
	}
	return p.IssueAdminMFASetup(h.cfg.JWTAdminSecret, id, login, role, h.r1AuthNow())
}

// Bind after restore sessions and before route registration. A missing journal
// closes sensitive commands while retaining the concrete emergency adapter.
func (h *Handler) WithR1Restrictions(binding *service.AdminRestrictions) (*Handler, error) {
	if h == nil || h.r1Sessions == nil {
		return nil, auth.ErrRestoreSession
	}
	security, err := h.security.WithR1Restrictions(binding)
	if err != nil {
		return nil, err
	}
	clone := *h
	clone.security = security
	return &clone, nil
}

func (h *Handler) WithR1SessionRevocations(revocations *service.SessionRevocations) (*Handler, error) {
	if h == nil || h.r1Sessions == nil || revocations == nil {
		return nil, auth.ErrRestoreSession
	}
	clone := *h
	clone.r1Revocations = revocations
	return &clone, nil
}
