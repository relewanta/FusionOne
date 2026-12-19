package orderdraft

import (
	"github.com/google/uuid"
	"math"
	"remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/billing"
	"remnawave-fusion/internal/domain/catalog"
	"time"
)

// AddonBasis is a trusted sourced current paid period at quote time. It is NOT a
// client entitlement claim; SQL locks/authentication establish its provenance.
type AddonBasis struct {
	OwnerID        string    `json:"owner_id"`
	PeriodID       string    `json:"period_id"`
	SourceOrderID  string    `json:"source_order_id"`
	PeriodRevision int64     `json:"period_revision"`
	AnchorVersion  int64     `json:"anchor_version"`
	BaseLimit      int64     `json:"base_limit"`
	PeriodStart    time.Time `json:"period_start"`
	PeriodEnd      time.Time `json:"period_end"`
	QuotedAt       time.Time `json:"quoted_at"`
	ValidUntil     time.Time `json:"valid_until"`
}

func addonID(v string) bool {
	u, e := uuid.Parse(v)
	return e == nil && u != uuid.Nil && u.String() == v
}
func DeviceExtension(terms catalog.OwnedTerms, quantity int64, b AddonBasis, limits Limits) (Quote, error) {
	t, err := catalog.RestoreOwned(terms.Snapshot(), terms.Hash())
	if err != nil {
		return Quote{}, err
	}
	if !addonID(b.OwnerID) || !addonID(b.PeriodID) || !addonID(b.SourceOrderID) || b.PeriodRevision <= 0 || b.AnchorVersion <= 0 || b.BaseLimit < 3 || quantity <= 0 || b.BaseLimit > math.MaxInt64-quantity {
		return Quote{}, ErrInvalid
	}
	for _, at := range []time.Time{b.PeriodStart, b.PeriodEnd, b.QuotedAt, b.ValidUntil} {
		if at.IsZero() || at.Year() < 1 || at.Year() > 9999 || at.Nanosecond()%1000 != 0 {
			return Quote{}, ErrInvalid
		}
	}
	if b.QuotedAt.Before(b.PeriodStart) || !b.QuotedAt.Before(b.PeriodEnd) || !b.ValidUntil.After(b.QuotedAt) || b.ValidUntil.After(b.PeriodEnd) {
		return Quote{}, ErrExpired
	}
	remaining := b.PeriodEnd.Sub(b.QuotedAt)
	if !b.QuotedAt.Add(remaining).Equal(b.PeriodEnd) {
		return Quote{}, billing.Code("duration_overflow")
	}
	if !limits.DeviceMaximumKnown || !limits.PSPMaximumKnown || limits.DeviceMaximum < 3 || limits.DeviceMaximum > order.MaxSafeMinor || limits.PSPMaximumMinor <= 0 || limits.PSPMaximumMinor > order.MaxSafeMinor || limits.DeviceEvidenceRef == "" || limits.PSPEvidenceRef == "" {
		return Quote{}, ErrCapabilityRequired
	}
	if b.BaseLimit+quantity > limits.DeviceMaximum {
		return Quote{}, billing.Code("device_cap_exceeded")
	}
	bt, err := t.BillingTerms()
	if err != nil {
		return Quote{}, err
	}
	amount, err := billing.AmountForDuration(bt, 0, quantity, remaining)
	if err != nil {
		return Quote{}, err
	}
	if amount.Decision != "ready" {
		return Quote{}, billing.Code(amount.Decision)
	}
	if amount.AmountMinor > order.MaxSafeMinor || amount.AmountMinor > limits.PSPMaximumMinor {
		return Quote{}, billing.Code("above_psp_maximum")
	}
	b.PeriodStart = b.PeriodStart.UTC()
	b.PeriodEnd = b.PeriodEnd.UTC()
	b.QuotedAt = b.QuotedAt.UTC()
	b.ValidUntil = b.ValidUntil.UTC()
	s := t.Snapshot()
	return Quote{Snapshot{QuoteVersion: 1, Kind: "device_extension", Terms: s, TermsHash: t.Hash(), Devices: b.BaseLimit + quantity, Units: quantity, AmountMinor: amount.AmountMinor, Currency: s.Currency, Rounding: s.Rounding, DeviceMaximum: limits.DeviceMaximum, PSPMaximumMinor: limits.PSPMaximumMinor, DeviceEvidenceRef: limits.DeviceEvidenceRef, PSPEvidenceRef: limits.PSPEvidenceRef, Addon: &b}}, nil
}
