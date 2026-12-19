package r1profile

import (
	"context"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
)

// OfflineSecuritySink never releases recovery. Cross-DB failure leaves ingress,
// bot and native workers closed, so retry can finish the same restrictive union.
type OfflineSecuritySink struct {
	reader *v1candidate.RestoreSessionReader
	repo   *repository.Repository
}

func NewOfflineSecuritySink(reader *v1candidate.RestoreSessionReader, repo *repository.Repository) (*OfflineSecuritySink, error) {
	if reader == nil || repo == nil {
		return nil, recovery.ErrPolicyRequired
	}
	return &OfflineSecuritySink{reader, repo}, nil
}
func (s *OfflineSecuritySink) HoldSecurityRecovery(ctx context.Context, epoch string) error {
	if err := s.reader.HoldSecurityRecovery(ctx, epoch); err != nil {
		return err
	}
	// Pending enrollment is ephemeral authentication state from the old snapshot.
	// Ordinary writers are closed by the primary hold; enabled factors and their
	// encryption keys/counters remain intact. Failure leaves recovery held.
	return s.repo.InvalidatePendingMFAForRecovery(ctx)
}
func (s *OfflineSecuritySink) ApplyRestriction(ctx context.Context, epoch string, intent recovery.SecurityIntent) error {
	// Recheck primary hold on every step; the offline caller owns exclusive recovery
	// and must not open ordinary ingress until complete owner/native reconciliation.
	if err := s.reader.ReplayRestriction(ctx, epoch, intent); err != nil {
		return err
	}
	return s.repo.ReplaySecurityRestriction(ctx, epoch, intent)
}
