package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"remnawave-fusion/internal/auth"
	"time"
)

var ErrConsentRequired = errors.New("current_legal_consent_required")

type purchaseEpochKey struct{}

// WithPurchaseEpoch is a constraint supplied AFTER adapter authentication, not
// authentication itself. It is never decoded from a request body/header.
func WithPurchaseEpoch(ctx context.Context, epoch string) context.Context {
	return context.WithValue(ctx, purchaseEpochKey{}, epoch)
}

// Caller holds the shared inbound policy lock in this same transaction.
func requireRestoreEpoch(ctx context.Context, tx *sql.Tx, expected string) error {
	if !validCatalogID(expected) {
		return auth.ErrRestoreSession
	}
	var actual string
	var hold bool
	if err := tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&actual, &hold); err != nil || hold || actual != expected {
		return auth.ErrRestoreSession
	}
	return nil
}

// Serving composition must use this constructor. Pure draft/PSP component
// fixtures can still exercise NewDraftStore independently of published legal data.
// An empty data policy permits reads of existing orders and balances only.
func NewConsentedDraftStore(ctx context.Context, db *sql.DB, policy DraftPolicy, now func() time.Time) (*DraftStore, error) {
	s, err := newDraftStore(ctx, db, policy, now)
	if err != nil {
		return nil, err
	}
	s.requireConsent = true
	return s, nil
}

// Caller holds inboundSaleLock: publication takes its exclusive counterpart.
// The immutable published bytes and the owner's exact current consent are both
// checked in the same transaction as draft/attempt creation or create admission.
func (s *DraftStore) consentVersion(ctx context.Context, tx *sql.Tx, owner string) (string, error) {
	if !s.requireConsent {
		return "", nil
	}
	if epoch, ok := ctx.Value(purchaseEpochKey{}).(string); ok {
		if err := requireRestoreEpoch(ctx, tx, epoch); err != nil {
			return "", err
		}
	}
	var version string
	if err := tx.QueryRowContext(ctx, `SELECT version FROM legal_current WHERE singleton`).Scan(&version); err != nil {
		return "", ErrLegalRevision
	}
	if _, _, err := readLegalRevision(ctx, tx, version); err != nil {
		return "", ErrLegalRevision
	}
	var accepted bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM benefit_consents WHERE user_id=$1 AND version=$2)`, owner, version).Scan(&accepted); err != nil {
		return "", err
	}
	if !accepted {
		return "", ErrConsentRequired
	}
	return version, nil
}

func (s *DraftStore) checkConsent(ctx context.Context, owner string) error {
	if !s.requireConsent {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = inboundSaleLock(ctx, tx); err != nil {
		return err
	}
	_, err = s.consentVersion(ctx, tx, owner)
	return err
}
