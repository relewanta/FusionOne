package r1profile

import (
	"context"
	"database/sql"
	"time"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"

	"remnawave-fusion/internal/payment"
)

// Sales resume requires a verified merchant profile and local safety checks.
type canonicalTestSalesAuthority struct {
	canonicalOwnerReadAuthority
	policy *BusinessConfig
	native bool
	config *config.Config
}

func (a canonicalTestSalesAuthority) VerifySalesResume(ctx context.Context, tx *sql.Tx, _ string, now time.Time) error {
	if !a.native {
		return v1candidate.ErrSalesConfiguration
	}
	if a.policy == nil || a.policy.Checkout == nil || a.policy.Checkout.LiveReadOnly {
		return v1candidate.ErrSalesMerchant
	}
	c := a.policy.Checkout
	if !a.policy.Limits.DeviceMaximumKnown || !a.policy.Limits.PSPMaximumKnown || a.policy.Limits.DeviceEvidenceRef == "" || a.policy.Limits.PSPEvidenceRef == "" {
		return v1candidate.ErrSalesMerchant
	}
	// Construct the selected provider to validate merchant binding and limits.
	if c.Live {
		if a.config == nil || c.Capabilities.CheckExternalCheckout() != "verified_external_checkout" {
			return v1candidate.ErrSalesMerchant
		}
		if _, err := c.liveProvider(a.config, func(context.Context, string) (string, error) { return "", actor.ErrForbidden }); err != nil {
			return err
		}
	} else {
		if c.Capabilities.Scope != "synthetic" || c.Capabilities.Merchant != payment.LocalSimulatorMerchant || c.Capabilities.Provider != "platega" || c.Capabilities.Currency != "RUB" {
			return v1candidate.ErrSalesMerchant
		}
		if _, err := c.provider(); err != nil {
			return err
		}
	}
	var safe bool
	err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM payment_attempts WHERE state IN ('creating','unknown')) AND NOT EXISTS(SELECT 1 FROM vpn_projection WHERE phase IN ('inflight','unknown') OR desired_generation<>applied_generation) AND EXISTS(SELECT 1 FROM inbound_policy_checks WHERE state='clear' AND checked_at<=$1 AND valid_until>$1) AND NOT EXISTS(SELECT 1 FROM inbound_policy_checks WHERE state<>'clear' OR checked_at>$1 OR valid_until<=$1)`, now).Scan(&safe)
	if err != nil {
		return err
	}
	if !safe {
		return v1candidate.ErrInboundUnsafe
	}
	return nil
}
