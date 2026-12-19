// Package order defines the v1 wire contract used by canonical order routes.
package order

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"time"
)

const MaxSafeMinor int64 = 9007199254740991

type Code string

func (c Code) Error() string { return string(c) }

type Context struct {
	Owner        string
	MaximumKnown bool
	MaximumMinor int64
}
type Request struct {
	SchemaVersion int    `json:"schema_version"`
	OwnerRef      string `json:"owner_ref"`
	Kind          string `json:"kind"`
	ProductRef    string `json:"product_ref"`
	Quantity      int64  `json:"quantity"`
	Currency      string `json:"currency"`
	Revision      int64  `json:"revision"`
}
type Quote struct {
	SchemaVersion  int      `json:"schema_version"`
	ID             string   `json:"id"`
	OwnerRef       string   `json:"owner_ref"`
	Kind           string   `json:"kind"`
	AmountMinor    int64    `json:"amount_minor"`
	Currency       string   `json:"currency"`
	Revision       int64    `json:"revision"`
	ValidUntil     string   `json:"valid_until"`
	Status         string   `json:"status"`
	AccessState    string   `json:"access_state"`
	AllowedActions []string `json:"allowed_actions"`
}
type Error struct {
	ErrorCode string `json:"error_code"`
	Revision  int64  `json:"revision"`
	Code      string `json:"code,omitempty"` // compatibility alias, if present
	Message   string `json:"error,omitempty"`
}

func member(v string, options ...string) bool {
	for _, o := range options {
		if v == o {
			return true
		}
	}
	return false
}
func validKind(v string) bool { return member(v, "ordinary_period", "device_extension", "bypass_pack") }
func uuid(v string) bool {
	if len(v) != 36 {
		return false
	}
	for i, c := range v {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Duplicate/unknown fields and extra payloads are rejected, including attempts
// to set client-side amount/rounding policy. No legacy packed-string parser.
func strict(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	v, e := d.Token()
	if e != nil || v != json.Delim('{') {
		return Code("invalid_payload")
	}
	m := map[string]json.RawMessage{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return Code("invalid_payload")
		}
		name, ok := k.(string)
		if !ok {
			return Code("invalid_payload")
		}
		if _, exists := m[name]; exists {
			return Code("invalid_payload")
		}
		var r json.RawMessage
		if d.Decode(&r) != nil {
			return Code("invalid_payload")
		}
		if member(name, "amount_minor", "schema_version", "revision", "quantity") && !regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`).Match(r) {
			return Code("invalid_payload")
		}
		m[name] = r
	}
	if _, e = d.Token(); e != nil {
		return Code("invalid_payload")
	}
	if _, e = d.Token(); !errors.Is(e, io.EOF) {
		return Code("invalid_payload")
	}
	b, _ := json.Marshal(m)
	d = json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return Code("invalid_payload")
	}
	return nil
}
func base(version int, owner, currency string, revision int64, c Context) error {
	if version != 1 {
		return Code("unsupported_version")
	}
	if c.Owner == "" || owner != c.Owner {
		return Code("owner_mismatch")
	}
	if currency != "RUB" {
		return Code("currency_unsupported")
	}
	if revision <= 0 || revision > MaxSafeMinor {
		return Code("revision_invalid")
	}
	return nil
}
func DecodeRequest(raw []byte, c Context) (Request, error) {
	var r Request
	if e := strict(raw, &r); e != nil {
		return r, e
	}
	if e := base(r.SchemaVersion, r.OwnerRef, r.Currency, r.Revision, c); e != nil {
		return r, e
	}
	if !validKind(r.Kind) || !uuid(r.ProductRef) || r.Quantity <= 0 || r.Quantity > MaxSafeMinor {
		return r, Code("selection_invalid")
	}
	return r, nil
}
func DecodeQuote(raw []byte, c Context) (Quote, error) {
	var q Quote
	if e := strict(raw, &q); e != nil {
		return q, e
	}
	if e := base(q.SchemaVersion, q.OwnerRef, q.Currency, q.Revision, c); e != nil {
		return q, e
	}
	if !c.MaximumKnown || c.MaximumMinor < 0 {
		return q, Code("capability_required")
	}
	if q.AmountMinor <= 0 || q.AmountMinor > MaxSafeMinor || q.AmountMinor > c.MaximumMinor {
		return q, Code("amount_out_of_range")
	}
	if !uuid(q.ID) || !validKind(q.Kind) {
		return q, Code("quote_invalid")
	}
	if parsed, e := time.Parse("2006-01-02T15:04:05Z", q.ValidUntil); e != nil || parsed.Format("2006-01-02T15:04:05Z") != q.ValidUntil {
		return q, Code("quote_invalid")
	}
	if !member(q.Status, "draft", "creating", "unknown", "pending", "paid", "access_pending", "purchased_scheduled", "fulfilled", "failed", "cancelled", "expired", "resolution_required", "refunded") || !member(q.AccessState, "pending", "unknown", "ready", "disabled", "banned", "recovery_hold", "expired") {
		return q, Code("quote_invalid")
	}
	if q.AllowedActions == nil {
		return q, Code("quote_invalid")
	}
	seen := map[string]bool{}
	for _, a := range q.AllowedActions {
		if !member(a, "pay", "resume", "refresh", "resolve", "cancel", "view", "refund_request") || seen[a] {
			return q, Code("quote_invalid")
		}
		seen[a] = true
	}
	return q, nil
}
func DecodeError(raw []byte) (Error, error) {
	var v Error
	if e := strict(raw, &v); e != nil {
		return v, e
	}
	if v.ErrorCode == "" || v.Revision < 0 || v.Revision > MaxSafeMinor || (v.Code != "" && v.Code != v.ErrorCode) {
		return v, Code("invalid_error")
	}
	return v, nil
}
