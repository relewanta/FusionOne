package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"remnawave-fusion/internal/contracts/order"
	"strings"
	"time"
)

var ErrVaultRequired = errors.New("private_offnode_writeonce_vault_required")
var ErrResolution = errors.New("provider_resolution_required")

// Assertions are operator evidence/configuration, never an automated gate PASS.
// Missing/unknown private/off-node/write-once facts close the operation.
type Vault interface {
	Facts(context.Context) (StoreFacts, error)
	Head(context.Context, Binding) (Stored, error)
	PutIfAbsent(context.Context, Envelope) (Stored, error)
}
type Guard struct {
	sealer    *Sealer
	store     Vault
	policyRef string
}

func NewGuard(sealer *Sealer, store Vault, approvedDataPolicyRef string) (*Guard, error) {
	if sealer == nil || store == nil || (reflect.ValueOf(store).Kind() == reflect.Pointer && reflect.ValueOf(store).IsNil()) || strings.TrimSpace(approvedDataPolicyRef) == "" {
		return nil, ErrPolicyRequired
	}
	return &Guard{sealer, store, approvedDataPolicyRef}, nil
}
func (g *Guard) ready(ctx context.Context, p Prepared) error {
	if p.data.DataPolicyRef != g.policyRef || p.data.Version != 1 || !canonicalUUID(p.OrderID()) {
		return ErrPolicyRequired
	}
	facts, err := g.store.Facts(ctx)
	if err != nil || !facts.Private || !facts.WriteOnce || !facts.OffNode || facts.DataPolicyRef != g.policyRef || strings.TrimSpace(facts.EvidenceRef) == "" {
		return ErrVaultRequired
	}
	return nil
}
func sameRecord(meta Stored, e Envelope) bool {
	return meta.Binding == e.Binding() && meta.KeyID == e.KeyID() && meta.LogicalHash == e.LogicalHash() && validHash(meta.CipherHash) && (!meta.Created || meta.CipherHash == e.CipherHash())
}
func (g *Guard) put(ctx context.Context, b Binding, raw []byte, claim bool) (Stored, error) {
	e, err := g.sealer.Seal(b, raw)
	if err != nil {
		return Stored{}, err
	}
	meta, err := g.store.PutIfAbsent(ctx, e)
	if err != nil {
		// An intent ACK loss is always ambiguous: NEVER infer that this caller won
		// or repeat create. Prepared/supplement writes can confirm their stored data.
		if claim {
			return Stored{}, ErrResolution
		}
		meta, err = g.store.Head(ctx, b)
		if err != nil || !sameRecord(meta, e) {
			return Stored{}, ErrUnconfirmed
		}
	}
	if !sameRecord(meta, e) {
		return Stored{}, ErrConflict
	}
	if claim && !meta.Created {
		return Stored{}, ErrResolution
	}
	return meta, nil
}

type PreparedReceipt struct{ meta Stored }

func (g *Guard) Prepare(ctx context.Context, p Prepared) (PreparedReceipt, error) {
	if err := g.ready(ctx, p); err != nil {
		return PreparedReceipt{}, err
	}
	meta, err := g.put(ctx, Binding{OrderID: p.OrderID(), Stage: "prepared"}, p.bytes(), false)
	if err != nil {
		return PreparedReceipt{}, err
	}
	return PreparedReceipt{meta}, nil
}

type Attempt struct {
	ID, Provider, Merchant string
	CreatedAt              time.Time
}
type Invoice struct {
	Provider, Merchant, OrderID, OwnerID, SnapshotHash, ExternalTx, PayURL, Currency string
	AmountMinor                                                                      int64
	ExpiresAt                                                                        time.Time
}

func (Invoice) String() string   { return "[private provider invoice]" }
func (Invoice) GoString() string { return "[private provider invoice]" }

type intentPayload struct {
	Version         int       `json:"version"`
	OrderID         string    `json:"order_id"`
	AttemptID       string    `json:"attempt_id"`
	Provider        string    `json:"provider"`
	Merchant        string    `json:"merchant"`
	PreparedLogical string    `json:"prepared_logical"`
	PreparedCipher  string    `json:"prepared_cipher"`
	CreatedAt       time.Time `json:"created_at"`
}
type txPayload struct {
	Version       int    `json:"version"`
	OrderID       string `json:"order_id"`
	AttemptID     string `json:"attempt_id"`
	Provider      string `json:"provider"`
	Merchant      string `json:"merchant"`
	ExternalTx    string `json:"external_tx"`
	IntentLogical string `json:"intent_logical"`
	IntentCipher  string `json:"intent_cipher"`
}

func validAttempt(a Attempt) bool {
	return canonicalUUID(a.ID) && a.Provider != "" && a.Merchant != "" && !a.CreatedAt.IsZero()
}

// Create gates ONE durable attempt. The T022 SQL journal must additionally
// prevent a new attempt ID while an older attempt for the order is unresolved.
// The provider adapter MUST verify its response binding using T004 capabilities;
// copying expected fields is not evidence of an actual merchant response.
func (g *Guard) Create(ctx context.Context, p Prepared, a Attempt, create func(context.Context, Attempt) (Invoice, error)) (Invoice, error) {
	if !validAttempt(a) || create == nil {
		return Invoice{}, ErrInvalid
	}
	prepared, err := g.Prepare(ctx, p)
	if err != nil {
		return Invoice{}, err
	}
	raw := makeIntent(p, a, prepared)
	intentMeta, err := g.put(ctx, Binding{OrderID: p.OrderID(), AttemptID: a.ID, Stage: "create_intent"}, raw, true)
	if err != nil {
		return Invoice{}, err
	}
	if ctx.Err() != nil {
		return Invoice{}, ErrResolution
	}
	invoice, err := create(ctx, a)
	if err != nil {
		return Invoice{}, ErrResolution
	}
	if err = validateInvoice(p, a, invoice); err != nil {
		return Invoice{}, err
	}
	return g.finish(ctx, p, a, intentMeta, invoice)
}
func makeIntent(p Prepared, a Attempt, prepared PreparedReceipt) []byte {
	intent := intentPayload{Version: 1, OrderID: p.OrderID(), AttemptID: a.ID, Provider: a.Provider, Merchant: a.Merchant, PreparedLogical: prepared.meta.LogicalHash, PreparedCipher: prepared.meta.CipherHash, CreatedAt: a.CreatedAt.UTC()}
	raw, _ := json.Marshal(intent)
	return raw
}

// Resolve never creates a provider transaction. resolve must independently
// authenticate a provider lookup and its order/merchant/amount binding (T004).
// An encrypted capsule or caller assertion is not that evidence. The T022
// journal retains unknown status until this callback can resolve the attempt.
func (g *Guard) Resolve(ctx context.Context, p Prepared, a Attempt, resolve func(context.Context, Attempt) (Invoice, error)) (Invoice, error) {
	if !validAttempt(a) || resolve == nil {
		return Invoice{}, ErrInvalid
	}
	intent, err := g.existingIntent(ctx, p, a)
	if err != nil {
		return Invoice{}, err
	}
	invoice, err := resolve(ctx, a)
	if err != nil {
		return Invoice{}, ErrResolution
	}
	if err = validateInvoice(p, a, invoice); err != nil {
		return Invoice{}, err
	}
	return g.finish(ctx, p, a, intent, invoice)
}

// Observe records an authenticated create-channel transaction ID before later
// lookup/verification. It proves neither payment nor owner/quote authenticity;
// the immutable intent links the observation and Resolve must still verify it.
func (g *Guard) Observe(ctx context.Context, p Prepared, a Attempt, transaction string) error {
	if !validAttempt(a) || transaction == "" || len(transaction) > 1024 || strings.ContainsAny(transaction, "\r\n") {
		return ErrInvalid
	}
	intent, err := g.existingIntent(ctx, p, a)
	if err != nil {
		return err
	}
	_, err = g.finish(ctx, p, a, intent, Invoice{ExternalTx: transaction})
	return err
}
func (g *Guard) existingIntent(ctx context.Context, p Prepared, a Attempt) (Stored, error) {
	prepared, err := g.Prepare(ctx, p)
	if err != nil {
		return Stored{}, err
	}
	raw := makeIntent(p, a, prepared)
	b := Binding{OrderID: p.OrderID(), AttemptID: a.ID, Stage: "create_intent"}
	expected, err := g.sealer.Seal(b, raw)
	if err != nil {
		return Stored{}, err
	}
	intent, err := g.store.Head(ctx, b)
	if err != nil || !sameRecord(intent, expected) {
		return Stored{}, ErrResolution
	}
	return intent, nil
}

func (g *Guard) finish(ctx context.Context, p Prepared, a Attempt, intent Stored, invoice Invoice) (Invoice, error) {
	supplement := txPayload{Version: 1, OrderID: p.OrderID(), AttemptID: a.ID, Provider: a.Provider, Merchant: a.Merchant, ExternalTx: invoice.ExternalTx, IntentLogical: intent.LogicalHash, IntentCipher: intent.CipherHash}
	raw, _ := json.Marshal(supplement)
	if _, err := g.put(ctx, Binding{OrderID: p.OrderID(), AttemptID: a.ID, Stage: "transaction"}, raw, false); err != nil {
		return Invoice{}, err
	}
	return invoice, nil
}
func validateInvoice(p Prepared, a Attempt, v Invoice) error {
	u, err := url.Parse(v.PayURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(v.PayURL) > 8192 || strings.ContainsAny(v.PayURL, "\\\r\n\t ") || strings.ContainsAny(v.ExternalTx, "\r\n") || v.ExternalTx == "" || len(v.ExternalTx) > 1024 || v.Provider != a.Provider || v.Merchant != a.Merchant || v.OrderID != p.OrderID() || v.OwnerID != p.OwnerID() || v.SnapshotHash != p.data.SnapshotHash || v.AmountMinor != p.data.AmountMinor || v.AmountMinor <= 0 || v.AmountMinor > order.MaxSafeMinor || v.Currency != p.data.Currency {
		return ErrResolution
	}
	return nil
}
