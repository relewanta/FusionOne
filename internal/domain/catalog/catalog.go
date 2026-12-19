// Package catalog implements the R1 ordinary-service catalog. Inputs are trusted
// server configuration, not client-selected rates, rounding or remote capability.
package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"math"
	"remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/billing"
	"sort"
)

var ErrInvalid = errors.New("invalid_catalog")
var ErrIncompatible = errors.New("incompatible_offer")
var ErrUnavailable = errors.New("offer_unavailable")

const IncludedDevices = 3

// ServerPolicy configures exactly one ordinary service; it is not proof that
// these groups exist or enforce shared admission on a real Panel/Node.
type ServerPolicy struct {
	ID              string   `json:"id"`
	Revision        int64    `json:"revision"`
	IncludedDevices int      `json:"included_devices"`
	SquadUUIDs      []string `json:"squad_uuids"`
}
type Policy struct{ data ServerPolicy }

func canonicalID(id string) bool {
	v, e := uuid.Parse(id)
	return e == nil && v != uuid.Nil && v.String() == id
}
func NewPolicy(input ServerPolicy) (Policy, error) {
	if !canonicalID(input.ID) || input.Revision <= 0 || input.IncludedDevices != IncludedDevices || len(input.SquadUUIDs) == 0 || len(input.SquadUUIDs) > 100 {
		return Policy{}, ErrInvalid
	}
	input.SquadUUIDs = append([]string(nil), input.SquadUUIDs...)
	sort.Strings(input.SquadUUIDs)
	for i, id := range input.SquadUUIDs {
		if !canonicalID(id) || (i > 0 && input.SquadUUIDs[i-1] == id) {
			return Policy{}, ErrInvalid
		}
	}
	return Policy{input}, nil
}
func (p Policy) Snapshot() ServerPolicy {
	v := p.data
	v.SquadUUIDs = append([]string(nil), v.SquadUUIDs...)
	return v
}
func hash(v any) string {
	raw, _ := json.Marshal(v)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
func (p Policy) Hash() string { return hash(p.data) }

type ServerOffer struct {
	ID               string `json:"id"`
	PolicyID         string `json:"policy_id"`
	Revision         int64  `json:"revision"`
	DurationDays     int64  `json:"duration_days"`
	BaseMinor        int64  `json:"base_minor"`
	SeatRateMinor    int64  `json:"seat_rate_minor"`
	RateBasisSeconds int64  `json:"rate_basis_seconds"`
	PSPMinimumMinor  int64  `json:"psp_minimum_minor"`
	IncludedDevices  int    `json:"included_devices"`
	Currency         string `json:"currency"`
	SaleState        string `json:"sale_state"`
	Rounding         string `json:"rounding_policy"`
}
type Snapshot struct {
	SchemaVersion int    `json:"schema_version"`
	OfferID       string `json:"offer_id"`
	OfferRevision int64  `json:"offer_revision"`
	// IncludedDevices is offer-specific. Zero is accepted only for stored
	// snapshots written before per-offer device limits existed; such snapshots
	// inherit the historical three-device service policy.
	IncludedDevices  int          `json:"included_devices,omitempty"`
	Policy           ServerPolicy `json:"policy"`
	PolicyHash       string       `json:"policy_hash"`
	DurationDays     int64        `json:"duration_days"`
	BaseMinor        int64        `json:"base_minor"`
	SeatRateMinor    int64        `json:"seat_rate_minor"`
	RateBasisSeconds int64        `json:"rate_basis_seconds"`
	PSPMinimumMinor  int64        `json:"psp_minimum_minor"`
	Currency         string       `json:"currency"`
	Rounding         string       `json:"rounding_policy"`
}

// OwnedTerms is a detached value. It does not assert ownership/payment/access;
// authenticated order mapping and financial acceptance remain separate use cases.
type OwnedTerms struct{ data Snapshot }
type Offer struct {
	terms OwnedTerms
	state string
}

func NewOffer(policy Policy, input ServerOffer) (Offer, error) {
	if input.Rounding == "" {
		return Offer{}, billing.PolicyRequired
	}
	p, e := NewPolicy(policy.Snapshot())
	if e != nil {
		return Offer{}, e
	}
	if input.PolicyID != p.data.ID || input.IncludedDevices < 3 || input.IncludedDevices > 10 || input.Currency != "RUB" {
		return Offer{}, ErrIncompatible
	}
	if !canonicalID(input.ID) || input.Revision <= 0 || input.DurationDays <= 0 || input.DurationDays > math.MaxInt32 || input.BaseMinor <= 0 || input.BaseMinor > order.MaxSafeMinor || input.SeatRateMinor < 0 || input.SeatRateMinor > order.MaxSafeMinor || input.PSPMinimumMinor < 0 || input.PSPMinimumMinor > order.MaxSafeMinor {
		return Offer{}, ErrInvalid
	}
	switch input.SaleState {
	case "draft", "available", "paused", "retired":
	default:
		return Offer{}, ErrInvalid
	}
	v := Snapshot{SchemaVersion: 1, OfferID: input.ID, OfferRevision: input.Revision, IncludedDevices: input.IncludedDevices, Policy: p.Snapshot(), PolicyHash: p.Hash(), DurationDays: input.DurationDays, BaseMinor: input.BaseMinor, SeatRateMinor: input.SeatRateMinor, RateBasisSeconds: input.RateBasisSeconds, PSPMinimumMinor: input.PSPMinimumMinor, Currency: input.Currency, Rounding: input.Rounding}
	terms := OwnedTerms{v}
	if _, e = terms.BillingTerms(); e != nil {
		return Offer{}, e
	}
	return Offer{terms, input.SaleState}, nil
}
func (o Offer) Select() (OwnedTerms, error) {
	if o.state != "available" {
		return OwnedTerms{}, ErrUnavailable
	}
	return o.terms, nil
}
func (t OwnedTerms) Snapshot() Snapshot {
	v := t.data
	v.Policy.SquadUUIDs = append([]string(nil), v.Policy.SquadUUIDs...)
	return v
}
func (t OwnedTerms) Hash() string { return hash(t.data) }
func (t OwnedTerms) IncludedDevices() int {
	if t.data.IncludedDevices >= 3 && t.data.IncludedDevices <= 10 {
		return t.data.IncludedDevices
	}
	return t.data.Policy.IncludedDevices
}
func (t OwnedTerms) BillingTerms() (billing.Terms, error) {
	v := t.data
	return billing.TermsFromServer(billing.ServerTariff{TariffID: v.OfferID, Revision: v.OfferRevision, PolicyID: v.PolicyHash, BaseMinor: v.BaseMinor, SeatRateMinor: v.SeatRateMinor, RateBasisSeconds: v.RateBasisSeconds, Rounding: v.Rounding, PSPMinimumMinor: v.PSPMinimumMinor, IncludedDevices: t.IncludedDevices()})
}

// RestoreOwned verifies a trusted stored snapshot, never consulting today's
// catalog or interpreting a prepared order as proof that money was received.
func RestoreOwned(snapshot Snapshot, expected string) (OwnedTerms, error) {
	if snapshot.SchemaVersion != 1 {
		return OwnedTerms{}, ErrInvalid
	}
	p, e := NewPolicy(snapshot.Policy)
	if e != nil {
		return OwnedTerms{}, e
	}
	if p.Hash() != snapshot.PolicyHash {
		return OwnedTerms{}, ErrIncompatible
	}
	included := snapshot.IncludedDevices
	if included == 0 {
		included = snapshot.Policy.IncludedDevices
	}
	o, e := NewOffer(p, ServerOffer{ID: snapshot.OfferID, PolicyID: snapshot.Policy.ID, Revision: snapshot.OfferRevision, DurationDays: snapshot.DurationDays, BaseMinor: snapshot.BaseMinor, SeatRateMinor: snapshot.SeatRateMinor, RateBasisSeconds: snapshot.RateBasisSeconds, PSPMinimumMinor: snapshot.PSPMinimumMinor, IncludedDevices: included, Currency: snapshot.Currency, SaleState: "available", Rounding: snapshot.Rounding})
	if e != nil {
		return OwnedTerms{}, e
	}
	t, _ := o.Select()
	// Keep the serialized shape and digest of pre-migration order snapshots.
	// Their absent value means the historical shared three-device policy.
	if snapshot.IncludedDevices == 0 {
		t.data.IncludedDevices = 0
	}
	if t.Hash() != expected {
		return OwnedTerms{}, ErrIncompatible
	}
	return t, nil
}
