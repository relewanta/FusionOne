package v1candidate

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
)

type SubscriptionTokens struct{ a *PeriodAllocator }

func NewSubscriptionTokens(a *PeriodAllocator) (*SubscriptionTokens, error) {
	if a == nil || a.db == nil {
		return nil, ErrActivationProof
	}
	return &SubscriptionTokens{a}, nil
}

func (s *SubscriptionTokens) EnsureSubscriptionToken(ctx context.Context, id uuid.UUID, candidate string) (string, error) {
	if s == nil || s.a == nil || id == uuid.Nil || !validFeedHWIDHash(candidate) {
		return "", ErrActivationProof
	}
	if actor.FromContext(ctx).Authorize(actor.Self, id.String()) != nil {
		return "", actor.ErrForbidden
	}
	tx, state, _, now, err := s.a.beginWithFence(ctx, id.String(), true)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var available bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM security_recovery_state WHERE singleton AND NOT recovery_hold AND restore_completed_at<=$2) AND NOT EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind='user' AND subject_id=$1 AND kind='ban')`, id, now).Scan(&available); err != nil {
		return "", err
	}
	if state != "enabled" || !available {
		return "", ErrActivationProof
	}
	var token string
	err = tx.QueryRowContext(ctx, `INSERT INTO combined_subscriptions(user_id,token) VALUES($1,$2) ON CONFLICT(user_id) DO UPDATE SET user_id=excluded.user_id RETURNING token`, id, candidate).Scan(&token)
	if err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}

// RotateSubscriptionToken revokes the previous combined-feed bearer in the same
// transaction that installs its replacement. The authenticated session epoch
// and recovery hold are checked under the policy fence before the update.
func (s *SubscriptionTokens) RotateSubscriptionToken(ctx context.Context, id uuid.UUID, candidate, epoch string) (string, error) {
	if s == nil || s.a == nil || id == uuid.Nil || !validFeedHWIDHash(candidate) || !validCatalogID(epoch) {
		return "", ErrActivationProof
	}
	if actor.FromContext(ctx).Authorize(actor.Self, id.String()) != nil {
		return "", actor.ErrForbidden
	}
	tx, err := s.a.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err = inboundSaleLock(ctx, tx); err != nil {
		return "", err
	}
	if err = requireRestoreEpoch(ctx, tx, epoch); err != nil {
		return "", err
	}
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT access_state FROM users WHERE id=$1 FOR UPDATE`, id).Scan(&state); err != nil {
		return "", err
	}
	if state != "enabled" {
		return "", ErrActivationProof
	}
	result, err := tx.ExecContext(ctx, `UPDATE combined_subscriptions SET token=$2 WHERE user_id=$1`, id, candidate)
	if err != nil {
		return "", err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 1 {
		return "", ErrActivationProof
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return candidate, nil
}

// Bearer lookup establishes ownership only. Canonical admission/snapshot/final
// recheck still authorize every response; a token alone grants no VPN right.
func (s *SubscriptionTokens) SubscriptionOwner(ctx context.Context, token string) (uuid.UUID, error) {
	if s == nil || s.a == nil || !validFeedHWIDHash(token) {
		return uuid.Nil, sql.ErrNoRows
	}
	var id uuid.UUID
	err := s.a.db.QueryRowContext(ctx, `SELECT c.user_id FROM combined_subscriptions c JOIN users u ON u.id=c.user_id WHERE c.token=$1 AND u.access_state='enabled' AND EXISTS(SELECT 1 FROM security_recovery_state WHERE singleton AND NOT recovery_hold AND restore_completed_at IS NOT NULL) AND NOT EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind='user' AND subject_id=u.id::text AND kind='ban')`, token).Scan(&id)
	return id, err
}
