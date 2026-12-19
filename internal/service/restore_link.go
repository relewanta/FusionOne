package service

import (
	"context"
	"github.com/google/uuid"
	"time"

	"remnawave-fusion/internal/auth"
)

// The write fence serializes restore against the entire identity lookup/write,
// not just the Redis claim. No process-local cache or restored Redis authority.
type RestoreLinkSource interface {
	RestoreOTPSource
	WithCurrentEpoch(context.Context, string, time.Time, func(context.Context) error) error
}

func (s *AccountLinkService) WithR1RestoreSessions(source RestoreLinkSource, now func() time.Time) (*AccountLinkService, error) {
	if s == nil || s.repo == nil || s.state == nil || s.state.Client() == nil || source == nil || now == nil {
		return nil, auth.ErrRestoreSession
	}
	clone := *s
	clone.restore = source
	clone.restoreNow = now
	return &clone, nil
}
func (s *AccountLinkService) checkLinkEpoch(ctx context.Context, epoch string) error {
	p, err := s.restore.ReadSessionPolicy(ctx)
	if err != nil || p.Available(s.restoreNow()) != nil || p.Epoch != epoch {
		return auth.ErrRestoreSession
	}
	return nil
}
func (s *AccountLinkService) telegramLinkKey(ctx context.Context, token string) (key, epoch string, err error) {
	if s.restore == nil {
		return "tg_link:" + token, "", nil
	}
	p, err := s.restore.ReadSessionPolicy(ctx)
	if err != nil || p.Available(s.restoreNow()) != nil {
		return "", "", auth.ErrRestoreSession
	}
	return "tg_link:r1:" + p.Epoch + ":" + token, p.Epoch, nil
}

// Only a verified challenge epoch from the server-side OTP port is accepted by
// the candidate consumer. The epochless legacy method remains closed when bound.
func (s *AccountLinkService) ProcessEmailLinkForEpoch(ctx context.Context, id uuid.UUID, email, verifiedEpoch string) (string, error) {
	if s == nil || s.restore == nil || id == uuid.Nil || verifiedEpoch == "" {
		return "", auth.ErrRestoreSession
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	message := ""
	err := s.restore.WithCurrentEpoch(ctx, verifiedEpoch, s.restoreNow(), func(bound context.Context) error {
		var e error
		message, e = s.processEmailLink(bound, id, email)
		return e
	})
	return message, err
}
