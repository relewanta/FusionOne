// Package orderdraft freezes a server quote; no invoice, payment or entitlement
// is created here. Other product producers remain closed until implemented.
package orderdraft

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"io"
	"remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/billing"
	"remnawave-fusion/internal/domain/catalog"
)

var ErrInvalid = errors.New("draft_invalid")
var ErrCapabilityRequired = errors.New("draft_capability_required")
var ErrSelectionChanged = errors.New("draft_selection_changed")
var ErrUnavailable = errors.New("draft_unavailable")
var ErrExpired = errors.New("draft_expired")
var ErrAccountChanged = errors.New("draft_account_changed")

// Limits are trusted, explicit server capabilities, not launch defaults or
// proof of native/PSP support. Unknown values close quote creation.
type Limits struct {
	DeviceMaximumKnown, PSPMaximumKnown bool
	DeviceMaximum, PSPMaximumMinor      int64
	DeviceEvidenceRef, PSPEvidenceRef   string
}
type Snapshot struct {
	Bypass            *BypassPackage   `json:"-"`
	Addon             *AddonBasis      `json:"addon,omitempty"`
	QuoteVersion      int              `json:"quote_version"`
	Kind              string           `json:"kind"`
	Terms             catalog.Snapshot `json:"terms"`
	TermsHash         string           `json:"terms_hash"`
	Devices           int64            `json:"devices"`
	Units             int64            `json:"units"`
	AmountMinor       int64            `json:"amount_minor"`
	Currency          string           `json:"currency"`
	Rounding          string           `json:"rounding_policy"`
	DeviceMaximum     int64            `json:"device_maximum"`
	PSPMaximumMinor   int64            `json:"psp_maximum_minor"`
	DeviceEvidenceRef string           `json:"device_evidence_ref"`
	PSPEvidenceRef    string           `json:"psp_evidence_ref"`
	Discount          *DiscountBasis   `json:"discount,omitempty"`
}

// Immutable scoped grant reference from server storage, never client pricing.
type DiscountBasis struct {
	GrantRef string `json:"grant_ref"`
	OwnerID  string `json:"owner_id"`
	Percent  int64  `json:"percent"`
}

func canonicalDiscountID(v string) bool {
	id, err := uuid.Parse(v)
	return err == nil && id != uuid.Nil && id.String() == v
}

type Quote struct{ data Snapshot }

func Ordinary(terms catalog.OwnedTerms, devices int64, limits Limits) (Quote, error) {
	return ordinary(terms, devices, limits, nil)
}
func DiscountedOrdinary(terms catalog.OwnedTerms, devices int64, limits Limits, basis DiscountBasis) (Quote, error) {
	return ordinary(terms, devices, limits, &basis)
}
func ordinary(terms catalog.OwnedTerms, devices int64, limits Limits, discount *DiscountBasis) (Quote, error) {
	// Revalidate even zero-value/forged internal terms; all amounts remain exact.
	t, err := catalog.RestoreOwned(terms.Snapshot(), terms.Hash())
	if err != nil {
		return Quote{}, err
	}
	s := t.Snapshot()
	includedDevices := int64(t.IncludedDevices())
	if !limits.DeviceMaximumKnown || !limits.PSPMaximumKnown || limits.DeviceMaximum < 3 || limits.DeviceMaximum > order.MaxSafeMinor || limits.PSPMaximumMinor <= 0 || limits.PSPMaximumMinor > order.MaxSafeMinor || limits.DeviceEvidenceRef == "" || limits.PSPEvidenceRef == "" {
		return Quote{}, ErrCapabilityRequired
	}
	if devices < includedDevices || devices > limits.DeviceMaximum {
		return Quote{}, ErrInvalid
	}
	money, err := t.BillingTerms()
	if err != nil {
		return Quote{}, err
	}
	amount, err := billing.Amount(money, s.BaseMinor, devices-includedDevices, s.DurationDays*86400)
	if discount != nil {
		if !canonicalDiscountID(discount.GrantRef) || !canonicalDiscountID(discount.OwnerID) || discount.Percent < 1 || discount.Percent > 100 {
			return Quote{}, ErrInvalid
		}
		amount, err = billing.AmountDiscounted(money, s.BaseMinor, devices-includedDevices, s.DurationDays*86400, discount.Percent)
	}
	if err != nil {
		return Quote{}, err
	}
	if amount.Decision != "ready" {
		return Quote{}, billing.Code(amount.Decision)
	}
	if amount.AmountMinor > order.MaxSafeMinor || amount.AmountMinor > limits.PSPMaximumMinor {
		return Quote{}, billing.Code("above_psp_maximum")
	}
	return Quote{Snapshot{QuoteVersion: 1, Kind: "ordinary_period", Terms: s, TermsHash: t.Hash(), Devices: devices, Units: 1, AmountMinor: amount.AmountMinor, Currency: s.Currency, Rounding: s.Rounding, DeviceMaximum: limits.DeviceMaximum, PSPMaximumMinor: limits.PSPMaximumMinor, DeviceEvidenceRef: limits.DeviceEvidenceRef, PSPEvidenceRef: limits.PSPEvidenceRef, Discount: discount}}, nil
}
func (q Quote) Snapshot() Snapshot {
	v := q.data
	if v.Discount != nil {
		copy := *v.Discount
		v.Discount = &copy
	}
	if v.Bypass != nil {
		copy := *v.Bypass
		copy.SquadUUIDs = append([]string(nil), copy.SquadUUIDs...)
		v.Bypass = &copy
	}
	if v.Addon != nil {
		copy := *v.Addon
		v.Addon = &copy
	}
	v.Terms.Policy.SquadUUIDs = append([]string(nil), v.Terms.Policy.SquadUUIDs...)
	return v
}
func (q Quote) Bytes() []byte {
	if q.data.Kind == "bypass_pack" && q.data.Bypass != nil {
		return q.bypassBytes()
	}
	v, _ := json.Marshal(q.data)
	return v
}
func (q Quote) Hash() string { v := sha256.Sum256(q.Bytes()); return hex.EncodeToString(v[:]) }

// Restore validates a closed snapshot and recomputes its exact amount using
// SAVED terms/capabilities, never today's catalog. Input is candidate JSONB or
// the strict duplicate-free recovery decoder; this is not payment authority.
func Restore(raw []byte, expected string) (Quote, error) {
	if len(raw) == 0 || len(raw) > 128*1024 {
		return Quote{}, ErrInvalid
	}
	var kind struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &kind) != nil {
		return Quote{}, ErrInvalid
	}
	if kind.Kind == "bypass_pack" {
		return restoreBypass(raw, expected)
	}
	var s Snapshot
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil {
		return Quote{}, ErrInvalid
	}
	if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
		return Quote{}, ErrInvalid
	}
	if s.QuoteVersion != 1 || (s.Kind != "ordinary_period" && s.Kind != "device_extension") {
		return Quote{}, ErrInvalid
	}
	terms, err := catalog.RestoreOwned(s.Terms, s.TermsHash)
	if err != nil {
		return Quote{}, err
	}
	limits := Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: s.DeviceMaximum, PSPMaximumMinor: s.PSPMaximumMinor, DeviceEvidenceRef: s.DeviceEvidenceRef, PSPEvidenceRef: s.PSPEvidenceRef}
	var q Quote
	if s.Kind == "ordinary_period" {
		if s.Units != 1 || s.Addon != nil {
			return Quote{}, ErrInvalid
		}
		if s.Discount != nil {
			q, err = DiscountedOrdinary(terms, s.Devices, limits, *s.Discount)
		} else {
			q, err = Ordinary(terms, s.Devices, limits)
		}
	} else {
		if s.Addon == nil || s.Discount != nil {
			return Quote{}, ErrInvalid
		}
		q, err = DeviceExtension(terms, s.Units, *s.Addon, limits)
	}
	if err != nil {
		return Quote{}, err
	}
	if q.Hash() != expected || q.data.AmountMinor != s.AmountMinor || q.data.Currency != s.Currency || q.data.Rounding != s.Rounding {
		return Quote{}, ErrInvalid
	}
	return q, nil
}
func VerifyRecoverySnapshot(kind string, version int, raw json.RawMessage, hash string, quantity, amountMinor int64, currency string) (json.RawMessage, error) {
	if (kind != "ordinary_period" && kind != "device_extension" && kind != "bypass_pack") || version != 1 {
		return nil, ErrInvalid
	}
	q, err := Restore(raw, hash)
	if err != nil {
		return nil, err
	}
	if kind != q.data.Kind || quantity != q.data.Units || amountMinor != q.data.AmountMinor || currency != q.data.Currency {
		return nil, ErrInvalid
	}
	return q.Bytes(), nil
}
