package recovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"remnawave-fusion/internal/contracts/order"
	"strings"
	"time"
)

var ErrPolicyRequired = errors.New("recovery_policy_required")
var ErrSnapshotUnsupported = errors.New("recovery_snapshot_unsupported")

// SnapshotVerifier is supplied by the versioned order producer. It validates
// the COMPLETE kind-specific schema/hash AND quantity/amount/currency binding,
// and returns canonical detached JSON.
// There is no permissive fallback for unknown quote versions or product kinds.
type SnapshotVerifier func(kind string, version int, raw json.RawMessage, hash string, quantity, amountMinor int64, currency string) (json.RawMessage, error)

// Mapping contains existing VERIFIED account bindings, never a client assertion.
// Actual collection/retention policy is external approved server configuration.
type Mapping struct {
	UserID        string `json:"user_id"`
	VerifiedEmail string `json:"verified_email,omitempty"`
	TelegramID    int64  `json:"telegram_id,omitempty"`
}
type ServerContext struct {
	Version         int             `json:"version"`
	OrderID         string          `json:"order_id"`
	OwnerID         string          `json:"owner_id"`
	Kind            string          `json:"kind"`
	AccountRevision int64           `json:"account_revision"`
	Quantity        int64           `json:"quantity"`
	AmountMinor     int64           `json:"amount_minor"`
	Currency        string          `json:"currency"`
	SnapshotVersion int             `json:"snapshot_version"`
	SnapshotHash    string          `json:"snapshot_hash"`
	Snapshot        json.RawMessage `json:"snapshot"`
	Mapping         Mapping         `json:"mapping"`
	CreatedAt       time.Time       `json:"created_at"`
	ValidUntil      time.Time       `json:"valid_until"`
	DataPolicyRef   string          `json:"data_policy_ref"`
	PaymentMethod   int             `json:"payment_method,omitempty"`
}
type Prepared struct{ data ServerContext }

func NewPreparedFromServer(expectedOwner string, input ServerContext, verify SnapshotVerifier) (Prepared, error) {
	if strings.TrimSpace(input.DataPolicyRef) == "" {
		return Prepared{}, ErrPolicyRequired
	}
	if verify == nil {
		return Prepared{}, ErrSnapshotUnsupported
	}
	if !canonicalUUID(expectedOwner) || input.OwnerID != expectedOwner || input.Mapping.UserID != expectedOwner || !canonicalUUID(input.OrderID) || input.Version != 1 || input.AccountRevision <= 0 || input.Quantity <= 0 || input.Quantity > order.MaxSafeMinor || input.AmountMinor <= 0 || input.AmountMinor > order.MaxSafeMinor || input.Currency != "RUB" || input.CreatedAt.IsZero() || !input.ValidUntil.After(input.CreatedAt) || input.SnapshotVersion <= 0 || len(input.Snapshot) == 0 || !json.Valid(input.Snapshot) || !validHash(input.SnapshotHash) {
		return Prepared{}, ErrInvalid
	}
	switch input.Kind {
	case "ordinary_period", "device_extension", "bypass_pack":
	default:
		return Prepared{}, ErrSnapshotUnsupported
	}
	if (strings.TrimSpace(input.Mapping.VerifiedEmail) == "" && input.Mapping.TelegramID <= 0) || input.Mapping.TelegramID < 0 || input.Mapping.TelegramID > order.MaxSafeMinor {
		return Prepared{}, ErrInvalid
	}
	canonical, err := verify(input.Kind, input.SnapshotVersion, append(json.RawMessage(nil), input.Snapshot...), input.SnapshotHash, input.Quantity, input.AmountMinor, input.Currency)
	if err != nil {
		return Prepared{}, err
	}
	if !json.Valid(canonical) || len(canonical) == 0 {
		return Prepared{}, ErrInvalid
	}
	input.Snapshot = append(json.RawMessage(nil), canonical...)
	input.CreatedAt = input.CreatedAt.UTC()
	input.ValidUntil = input.ValidUntil.UTC()
	prepared := Prepared{input}
	if len(prepared.bytes()) > MaxPlaintext {
		return Prepared{}, ErrInvalid
	}
	return prepared, nil
}
func (p Prepared) bytes() []byte   { raw, _ := json.Marshal(p.data); return raw }
func (p Prepared) OrderID() string { return p.data.OrderID }
func (p Prepared) OwnerID() string { return p.data.OwnerID }
func (Prepared) String() string    { return "[private prepared recovery context]" }
func (Prepared) GoString() string  { return "[private prepared recovery context]" }

// UnverifiedServerContext is for offline reconciliation, never paid-access authority.
func (p Prepared) UnverifiedServerContext() ServerContext {
	v := p.data
	v.Snapshot = append(json.RawMessage(nil), v.Snapshot...)
	return v
}

// rejectDuplicateJSON rejects case-folded duplicate keys at ANY nesting depth.
func rejectDuplicateJSON(d *json.Decoder) error {
	token, err := d.Token()
	if err != nil {
		return ErrInvalid
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return ErrInvalid
			}
			name, ok := key.(string)
			if !ok {
				return ErrInvalid
			}
			name = strings.ToLower(name)
			if seen[name] {
				return ErrInvalid
			}
			seen[name] = true
			if err = rejectDuplicateJSON(d); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err = rejectDuplicateJSON(d); err != nil {
				return err
			}
		}
	default:
		return ErrInvalid
	}
	_, err = d.Token()
	if err != nil {
		return ErrInvalid
	}
	return nil
}

// ValidateJSONStructure bounds size/depth and rejects case-folded duplicate
// keys at every level. It does not validate a product/provider schema.
func ValidateJSONStructure(raw []byte) error {
	if len(raw) == 0 || len(raw) > MaxPlaintext || !json.Valid(raw) {
		return ErrInvalid
	}
	check := json.NewDecoder(bytes.NewReader(raw))
	check.UseNumber()
	if err := rejectDuplicateJSON(check); err != nil {
		return err
	}
	if err := check.Decode(new(any)); !errors.Is(err, io.EOF) {
		return ErrInvalid
	}
	return nil
}
func strictRecoveryJSON(raw []byte, target any) error {
	if err := ValidateJSONStructure(raw); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return ErrInvalid
	}
	if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
		return ErrInvalid
	}
	return nil
}

// DecodePreparedUnverified does not re-establish a customer's identity or paid
// status. expectedOwner must come from independent fresh restore verification.
func DecodePreparedUnverified(e Envelope, plain []byte, expectedOwner string, verify SnapshotVerifier) (Prepared, error) {
	if e.Binding().Stage != "prepared" {
		return Prepared{}, ErrInvalid
	}
	return RestorePreparedFromServerDB(plain, e.Binding().OrderID, expectedOwner, verify)
}

// RestorePreparedFromServerDB validates a saved private candidate journal
// context. This is an immutable preparation record, NEVER payment authority.
func RestorePreparedFromServerDB(raw []byte, expectedOrder, expectedOwner string, verify SnapshotVerifier) (Prepared, error) {
	var input ServerContext
	if err := strictRecoveryJSON(raw, &input); err != nil {
		return Prepared{}, err
	}
	if input.OrderID != expectedOrder || !canonicalUUID(expectedOrder) {
		return Prepared{}, ErrInvalid
	}
	return NewPreparedFromServer(expectedOwner, input, verify)
}
