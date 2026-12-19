package orderdraft

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"

	"github.com/google/uuid"
	"remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/billing"
)

// BypassPackage is trusted server catalog/configuration, never a client DTO.
// Bytes are a single immutable purchase, without ordinary duration or devices.
type BypassPackage struct {
	ID              string   `json:"id"`
	Revision        int64    `json:"revision"`
	Bytes           int64    `json:"bytes,string"`
	PriceMinor      int64    `json:"price_minor"`
	Currency        string   `json:"currency"`
	Rounding        string   `json:"rounding_policy"`
	PSPMinimumMinor int64    `json:"psp_minimum_minor"`
	SquadUUIDs      []string `json:"squad_uuids"`
}
type bypassWire struct {
	QuoteVersion    int           `json:"quote_version"`
	Kind            string        `json:"kind"`
	Package         BypassPackage `json:"package"`
	Units           int64         `json:"units"`
	AmountMinor     int64         `json:"amount_minor"`
	Currency        string        `json:"currency"`
	Rounding        string        `json:"rounding_policy"`
	PSPMaximumMinor int64         `json:"psp_maximum_minor"`
	PSPEvidenceRef  string        `json:"psp_evidence_ref"`
}

func BypassFromServer(p BypassPackage, limits Limits) (Quote, error) {
	id, err := uuid.Parse(p.ID)
	if err != nil || id == uuid.Nil || id.String() != p.ID || p.Revision <= 0 || p.Bytes <= 0 || p.PriceMinor <= 0 || p.PriceMinor > order.MaxSafeMinor || p.Currency != "RUB" || len(p.SquadUUIDs) == 0 || len(p.SquadUUIDs) > 100 {
		return Quote{}, ErrInvalid
	}
	if !limits.PSPMaximumKnown || limits.PSPEvidenceRef == "" || limits.PSPMaximumMinor <= 0 || limits.PSPMaximumMinor > order.MaxSafeMinor {
		return Quote{}, ErrCapabilityRequired
	}
	p.SquadUUIDs = append([]string(nil), p.SquadUUIDs...)
	sort.Strings(p.SquadUUIDs)
	for i, s := range p.SquadUUIDs {
		id, err := uuid.Parse(s)
		if err != nil || id == uuid.Nil || id.String() != s || (i > 0 && s == p.SquadUUIDs[i-1]) {
			return Quote{}, ErrInvalid
		}
	}
	// Reuse the exact calculator for the flat integer price (zero rate/quantity).
	// The unit basis contributes nothing; no duration or launch rounding default.
	terms, err := billing.TermsFromServer(billing.ServerTariff{TariffID: p.ID, Revision: p.Revision, PolicyID: "bypass_pack", BaseMinor: p.PriceMinor, RateBasisSeconds: 1, Rounding: p.Rounding, PSPMinimumMinor: p.PSPMinimumMinor})
	if err != nil {
		return Quote{}, err
	}
	amount, err := billing.Amount(terms, p.PriceMinor, 0, 0)
	if err != nil {
		return Quote{}, err
	}
	if amount.Decision != "ready" {
		return Quote{}, billing.Code(amount.Decision)
	}
	if amount.AmountMinor > limits.PSPMaximumMinor {
		return Quote{}, billing.Code("above_psp_maximum")
	}
	return Quote{Snapshot{QuoteVersion: 1, Kind: "bypass_pack", Bypass: &p, Units: 1, AmountMinor: amount.AmountMinor, Currency: p.Currency, Rounding: p.Rounding, PSPMaximumMinor: limits.PSPMaximumMinor, PSPEvidenceRef: limits.PSPEvidenceRef}}, nil
}
func (q Quote) bypassBytes() []byte {
	v := q.data
	raw, _ := json.Marshal(bypassWire{v.QuoteVersion, v.Kind, *v.Bypass, v.Units, v.AmountMinor, v.Currency, v.Rounding, v.PSPMaximumMinor, v.PSPEvidenceRef})
	return raw
}
func restoreBypass(raw []byte, expected string) (Quote, error) {
	var v bypassWire
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF || v.QuoteVersion != 1 || v.Kind != "bypass_pack" || v.Units != 1 {
		return Quote{}, ErrInvalid
	}
	q, err := BypassFromServer(v.Package, Limits{PSPMaximumKnown: true, PSPMaximumMinor: v.PSPMaximumMinor, PSPEvidenceRef: v.PSPEvidenceRef})
	if err != nil {
		return Quote{}, err
	}
	if q.Hash() != expected || q.data.AmountMinor != v.AmountMinor || q.data.Currency != v.Currency || q.data.Rounding != v.Rounding {
		return Quote{}, ErrInvalid
	}
	return q, nil
}
