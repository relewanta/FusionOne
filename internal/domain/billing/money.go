// Package billing contains pure, exact money/quote rules from the T-005 contract.
// It is deliberately not wired into production writers, storage or adapters.
package billing

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"time"
)

type Code string

func (c Code) Error() string { return string(c) }

const (
	PolicyRequired Code = "policy_required"
	InvalidPolicy  Code = "invalid_policy"
	InvalidInput   Code = "invalid_input"
)

// ServerTariff is trusted server configuration, never a client request DTO.
// Every rate/basis/minimum below is a fixture input, not a launch price policy.
type ServerTariff struct {
	TariffID         string `json:"tariff_id"`
	Revision         int64  `json:"revision"`
	PolicyID         string `json:"policy_id"`
	IncludedDevices  int    `json:"included_devices,omitempty"`
	BaseMinor        int64  `json:"base_minor"`
	SeatRateMinor    int64  `json:"seat_rate_minor"`
	RateBasisSeconds int64  `json:"rate_basis_seconds"`
	Rounding         string `json:"rounding"`
	PSPMinimumMinor  int64  `json:"psp_minimum_minor"`
}

// Terms is a value snapshot with no exported fields, setters or JSON decoder.
// Provenance is an assumption at this server-only constructor boundary; this
// package does not authenticate a real HTTP caller or a tariff administrator.
type Terms struct{ config ServerTariff }

func TermsFromServer(config ServerTariff) (Terms, error) {
	if config.Rounding == "" {
		return Terms{}, PolicyRequired
	}
	if config.Rounding != "half_up" && config.Rounding != "floor" && config.Rounding != "ceil" {
		return Terms{}, InvalidPolicy
	}
	// Historical snapshots predate per-tariff included-device counts. Preserve
	// their established three-device terms when restoring them.
	if config.IncludedDevices == 0 {
		config.IncludedDevices = 3
	}
	if config.TariffID == "" || config.Revision <= 0 || config.PolicyID == "" || config.IncludedDevices < 3 || config.IncludedDevices > 10 || config.BaseMinor < 0 || config.SeatRateMinor < 0 || config.PSPMinimumMinor < 0 || config.RateBasisSeconds <= 0 {
		return Terms{}, InvalidInput
	}
	return Terms{config: config}, nil
}

func (t Terms) Snapshot() ServerTariff { return t.config }

func (t Terms) Hash() string { return fingerprint(t.config) }

func fingerprint(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err) // All callers supply closed, JSON-safe value types.
	}
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

type Selection struct {
	Devices  int64 `json:"devices"`
	Quantity int64 `json:"quantity"`
}

// DecodeSelection rejects attempts to inject rounding, rates or tariff terms.
func DecodeSelection(raw []byte) (Selection, error) {
	var s Selection
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return s, Code("invalid_client_selection")
	}
	if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
		return s, Code("invalid_client_selection")
	}
	return s, nil
}

type Calculation struct {
	AmountMinor int64  `json:"amount_minor"`
	Decision    string `json:"decision"`
	TermsHash   string `json:"terms_hash"`
}

// Amount combines the entire rational expression before rounding exactly once.
// base + rate * quantity * seconds / basis is evaluated with arbitrary precision.
func Amount(terms Terms, base, quantity, seconds int64) (Calculation, error) {
	nanos := new(big.Int).Mul(big.NewInt(seconds), big.NewInt(1_000_000_000))
	return amountNanos(terms, base, quantity, nanos)
}

func amountNanos(terms Terms, base, quantity int64, nanos *big.Int) (Calculation, error) {
	return discountedNanos(terms, base, quantity, nanos, 0)
}

// AmountDiscounted applies an explicitly supplied SERVER percent to the exact
// whole expression before its one final rounding. It does not consume a grant
// or authorize a promotion. Zero/PSP-minimum outcomes remain explicit decisions.
func AmountDiscounted(terms Terms, base, quantity, seconds, percent int64) (Calculation, error) {
	if percent < 1 || percent > 100 {
		return Calculation{}, InvalidInput
	}
	nanos := new(big.Int).Mul(big.NewInt(seconds), big.NewInt(1_000_000_000))
	return discountedNanos(terms, base, quantity, nanos, percent)
}
func discountedNanos(terms Terms, base, quantity int64, nanos *big.Int, percent int64) (Calculation, error) {
	config := terms.config
	if config.Rounding == "" {
		return Calculation{}, PolicyRequired
	}
	if _, err := TermsFromServer(config); err != nil {
		return Calculation{}, err
	}
	if base < 0 || quantity < 0 || nanos.Sign() < 0 {
		return Calculation{}, InvalidInput
	}
	den := new(big.Int).Mul(big.NewInt(config.RateBasisSeconds), big.NewInt(1_000_000_000))
	num := new(big.Int).Mul(big.NewInt(config.SeatRateMinor), big.NewInt(quantity))
	num.Mul(num, nanos)
	num.Add(num, new(big.Int).Mul(big.NewInt(base), den))
	if percent > 0 {
		num.Mul(num, big.NewInt(100-percent))
		den.Mul(den, big.NewInt(100))
	}
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(num, den, rem)
	roundUp := config.Rounding == "ceil" && rem.Sign() > 0
	if config.Rounding == "half_up" {
		roundUp = new(big.Int).Lsh(new(big.Int).Set(rem), 1).Cmp(den) >= 0
	}
	if roundUp {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return Calculation{}, Code("amount_overflow")
	}
	result := Calculation{AmountMinor: q.Int64(), Decision: "ready", TermsHash: terms.Hash()}
	if result.AmountMinor == 0 {
		result.Decision = "zero_amount_requires_resolution"
	} else if result.AmountMinor < config.PSPMinimumMinor {
		result.Decision = "below_psp_minimum"
	}
	return result, nil
}

// AmountForDuration retains exact nanoseconds and rounds the final total once.
func AmountForDuration(terms Terms, base, quantity int64, remaining time.Duration) (Calculation, error) {
	return amountNanos(terms, base, quantity, big.NewInt(int64(remaining)))
}
