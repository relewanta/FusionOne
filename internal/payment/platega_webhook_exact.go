package payment

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"remnawave-fusion/internal/recovery"
)

// Observation is a detached fact candidate. Only AuthenticatedWebhook and
// ExactStatus can supply authenticated/verified inputs to the money store.
// A callback authentication does NOT establish ownership or paid-at time.
type Observation struct {
	Provider              string        `json:"provider"`
	Merchant              string        `json:"merchant"`
	Transaction           string        `json:"transaction"`
	Status                string        `json:"status"`
	AmountMinor           int64         `json:"amount_minor"`
	Currency              string        `json:"currency"`
	Payload               string        `json:"payload"`
	Origin                string        `json:"origin"`
	Binding               *ExactContext `json:"binding,omitempty"`
	PaidAt                *time.Time    `json:"paid_at,omitempty"`
	PaidTimeReference     string        `json:"paid_time_reference,omitempty"`
	RefundedAmountMinor   *int64        `json:"refunded_amount_minor,omitempty"`
	RefundableAmountMinor *int64        `json:"refundable_amount_minor,omitempty"`
	RefundID              string        `json:"refund_id,omitempty"`
	RefundStatus          string        `json:"refund_status,omitempty"`
	RefundAmountMinor     *int64        `json:"refund_amount_minor,omitempty"`
}
type AuthenticatedWebhook struct {
	data          Observation
	authenticated bool
}

func (AuthenticatedWebhook) String() string   { return "[private authenticated payment callback]" }
func (AuthenticatedWebhook) GoString() string { return "[private authenticated payment callback]" }
func (e AuthenticatedWebhook) Values() (Observation, error) {
	if !e.authenticated {
		return Observation{}, ErrExactResponse
	}
	return e.data, nil
}
func (p *ExactPlatega) DecodeWebhook(r *http.Request) (AuthenticatedWebhook, error) {
	if r == nil || r.Method != http.MethodPost || !p.ValidateWebhook(r) {
		return AuthenticatedWebhook{}, ErrExactResponse
	}
	content := r.Header.Get("Content-Type")
	if content != "application/json" && !strings.HasPrefix(content, "application/json;") {
		return AuthenticatedWebhook{}, ErrExactResponse
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 65537))
	if err != nil || len(raw) > 65536 || recovery.ValidateJSONStructure(raw) != nil {
		return AuthenticatedWebhook{}, ErrExactResponse
	}
	var body struct {
		ID, Status, Currency, Payload, RefundID, RefundStatus string
		Amount                                                json.RawMessage
		PaymentMethod                                         json.RawMessage
		RefundAmount                                          json.RawMessage
		RefundedAmount, RefundableAmount                      json.RawMessage
	}
	if json.Unmarshal(raw, &body) != nil || !exactID(body.ID) || body.Currency != "RUB" || len(body.Payload) > 8192 {
		return AuthenticatedWebhook{}, ErrExactResponse
	}
	amount, err := exactMinor(body.Amount)
	if err != nil {
		return AuthenticatedWebhook{}, err
	}
	switch body.Status {
	case "CONFIRMED", "CANCELED", "CHARGEBACKED", "PARTIALLY_REFUNDED", "DISPUTED":
	default:
		return AuthenticatedWebhook{}, ErrExactResponse
	}
	var method int
	if len(body.PaymentMethod) > 0 && (json.Unmarshal(body.PaymentMethod, &method) != nil || !knownPlategaMethod(method)) {
		return AuthenticatedWebhook{}, ErrExactResponse
	}
	o := Observation{Provider: "platega", Merchant: p.cfg.MerchantID, Transaction: body.ID, Status: body.Status, AmountMinor: amount, Currency: body.Currency, Payload: body.Payload, Origin: "webhook"}
	// Preserve provider refund details as an observation only. The independently
	// verified refund workflow decides whether a financial event may be written.
	if body.RefundID != "" && !exactID(body.RefundID) {
		return AuthenticatedWebhook{}, ErrExactResponse
	}
	if len(body.RefundStatus) > 32 || strings.ContainsAny(body.RefundStatus, "\r\n") {
		return AuthenticatedWebhook{}, ErrExactResponse
	}
	o.RefundID, o.RefundStatus = body.RefundID, body.RefundStatus
	if len(body.RefundAmount) > 0 && !bytes.Equal(body.RefundAmount, []byte("null")) {
		minor, err := exactMinor(body.RefundAmount)
		if err != nil {
			return AuthenticatedWebhook{}, err
		}
		o.RefundAmountMinor = &minor
	}
	for _, field := range []struct {
		raw    json.RawMessage
		target **int64
	}{{body.RefundedAmount, &o.RefundedAmountMinor}, {body.RefundableAmount, &o.RefundableAmountMinor}} {
		if len(field.raw) > 0 && !bytes.Equal(field.raw, []byte("null")) {
			value, err := exactAmount(field.raw, true)
			if err != nil {
				return AuthenticatedWebhook{}, err
			}
			*field.target = &value
		}
	}
	if reference, err := p.InspectReference(body.Payload); err == nil {
		if method != 0 && providerMethod(reference.PaymentMethod) != method {
			return AuthenticatedWebhook{}, ErrExactResponse
		}
		o.Binding = &reference
	} else if method != 0 && method != 2 {
		enabled := false
		for _, configured := range p.PaymentMethods() {
			if configured.ID == method {
				enabled = true
				break
			}
		}
		if !enabled {
			return AuthenticatedWebhook{}, ErrExactResponse
		}
	}
	return AuthenticatedWebhook{data: o, authenticated: true}, nil
}

// InspectReference authenticates OUR server reference only. It proves neither
// a provider transaction nor payment; lookup and frozen SQL matching follow.
func (p *ExactPlatega) InspectReference(reference string) (ExactContext, error) {
	parts := strings.Split(reference, ".")
	if len(parts) != 3 || len(reference) > PlategaPayloadMaxBytes {
		return ExactContext{}, ErrExactResponse
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || recovery.ValidateJSONStructure(raw) != nil {
		return ExactContext{}, ErrExactResponse
	}
	var body referenceBody
	if json.Unmarshal(raw, &body) != nil || !body.Context.valid() || !p.verifyReference(reference, body.Context) {
		return ExactContext{}, ErrExactResponse
	}
	return body.Context, nil
}
func (s ExactStatus) Values() (ExactContext, string, string, error) {
	if !s.verified {
		return ExactContext{}, "", "", ErrExactResponse
	}
	return s.expected, s.merchant, s.transaction, nil
}
func (s ExactStatus) Observation() (Observation, error) {
	e, merchant, transaction, err := s.Values()
	if err != nil {
		return Observation{}, err
	}
	// The signed payload was already checked by Lookup; no raw callback/header
	// is copied here. Scope/context identifies the immutable candidate order.
	return Observation{Provider: "platega", Merchant: merchant, Transaction: transaction, Status: s.state, AmountMinor: e.AmountMinor, Currency: e.Currency, Origin: "poll", Binding: &e}, nil
}
