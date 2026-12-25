package payment

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/contracts/integration"
	"remnawave-fusion/internal/recovery"
)

var ErrExactConfig = errors.New("platega_exact_config_required")
var ErrLiveFinancialDisabled = errors.New("platega_live_operations_not_authorized")
var ErrExactResponse = errors.New("platega_response_requires_resolution")
var ErrCustomerEmailRequired = errors.New("verified_customer_email_required")

// Application limits, not Platega maxima. The merchant has round-tripped
// 2048 and 2049 payload bytes; keep our signed reference within 2048 bytes.
const PlategaPayloadMaxBytes = 2048
const PlategaExportMaxBytes = 65536

// ExactConfig is trusted server input, not an HTTP DTO. No environment/default
// secret or real credentials are loaded. Fixture mode permits literal loopback
// only. Live operations are disabled unless separately authorized/configured.
type ExactConfig struct {
	Endpoint, MerchantID, Secret      string
	ReturnURL, FailedURL              string
	OrderReturnOrigin                 string
	AllowedReturnOrigins              []string
	Fixture, LiveOperationsAuthorized bool
	LiveReadOnlyAuthorized            bool
	Capabilities                      integration.MerchantCapabilities
	CurrentPayloadKey                 string
	PayloadKeys                       map[string][]byte
	Definitive400EvidenceRef          string
	Timeout                           time.Duration
	CustomerEmail                     func(context.Context, string) (string, error)
	TestInvoice                       *TestInvoiceAuthorization
	TestLostCreateResponse            bool
	SyntheticUnpaidCancellation       bool
}

// TestInvoiceAuthorization restricts a live create to one frozen, one-ruble
// attempt. Consume must durably record the dispatch before returning success;
// a failed or ambiguous dispatch is never retried with the same authorization.
type TestInvoiceAuthorization struct {
	context ExactContext
	consume func(context.Context, ExactContext) error
	used    atomic.Bool
}

func NewTestInvoiceAuthorization(e ExactContext, consume func(context.Context, ExactContext) error) (*TestInvoiceAuthorization, error) {
	a := &TestInvoiceAuthorization{context: e, consume: consume}
	if !a.matches(e) {
		return nil, ErrExactConfig
	}
	return a, nil
}

func (a *TestInvoiceAuthorization) matches(e ExactContext) bool {
	return a != nil && a.consume != nil && e.valid() && e.AmountMinor == 100 && a.context == e && time.Now().UTC().Before(e.ValidUntil)
}

type ExactPlatega struct {
	cfg  ExactConfig
	http *http.Client
}

func NewExactPlatega(cfg ExactConfig) (*ExactPlatega, error) {
	if cfg.SyntheticUnpaidCancellation && !cfg.Fixture {
		return nil, ErrExactConfig
	}
	for _, method := range cfg.Capabilities.PaymentMethods {
		if !knownPlategaMethod(method) {
			return nil, ErrExactConfig
		}
	}
	if cfg.TestLostCreateResponse && (cfg.Fixture || cfg.TestInvoice == nil) {
		return nil, ErrExactConfig
	}
	if cfg.TestInvoice != nil && (cfg.Fixture || !cfg.LiveReadOnlyAuthorized || !cfg.TestInvoice.matches(cfg.TestInvoice.context) || cfg.Capabilities.Currency != "RUB") {
		return nil, ErrExactConfig
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || cfg.Secret == "" || !exactID(cfg.MerchantID) || cfg.Timeout <= 0 || cfg.Timeout > 30*time.Second || cfg.CurrentPayloadKey == "" || len(cfg.PayloadKeys) == 0 {
		return nil, ErrExactConfig
	}
	if cfg.Fixture {
		ip := net.ParseIP(u.Hostname())
		if ip == nil || !ip.IsLoopback() || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, ErrExactConfig
		}
	} else if !OfficialPlategaAPIEndpoint(cfg.Endpoint) {
		return nil, ErrExactConfig
	}
	if cfg.OrderReturnOrigin != "" {
		if cfg.ReturnURL != "" || cfg.FailedURL != "" {
			return nil, ErrExactConfig
		}
		if _, err := OrderReturnURL(cfg.OrderReturnOrigin, cfg.AllowedReturnOrigins, cfg.MerchantID); err != nil {
			return nil, err
		}
		cfg.AllowedReturnOrigins = append([]string(nil), cfg.AllowedReturnOrigins...)
	} else if len(cfg.AllowedReturnOrigins) > 0 {
		return nil, ErrExactConfig
	}
	for _, value := range []string{cfg.ReturnURL, cfg.FailedURL} {
		if value != "" {
			u, err := url.Parse(value)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || len(value) > 8192 {
				return nil, ErrExactConfig
			}
		}
	}
	keys := make(map[string][]byte, len(cfg.PayloadKeys))
	for id, key := range cfg.PayloadKeys {
		if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`).MatchString(id) || len(key) != 32 || bytes.Equal(key, make([]byte, 32)) || bytes.Equal(key, []byte(cfg.Secret)) {
			return nil, ErrExactConfig
		}
		keys[id] = append([]byte(nil), key...)
	}
	if _, ok := keys[cfg.CurrentPayloadKey]; !ok {
		return nil, ErrExactConfig
	}
	cfg.PayloadKeys = keys
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if cfg.Fixture {
		transport.Proxy = nil
	}
	client := &http.Client{Transport: transport, Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("platega_redirect_rejected") }}
	return &ExactPlatega{cfg, client}, nil
}

// OfficialPlategaAPIEndpoint accepts only the two HTTPS API hosts currently
// documented by Platega. Payment-form redirect hosts are intentionally not
// accepted here; the API returns those per transaction.
func OfficialPlategaAPIEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return false
	}
	switch u.Host {
	case "api.payplatform.cc", "api.eu.payplatform.cc":
		return true
	default:
		return false
	}
}
func (ExactConfig) String() string              { return "[private exact Platega configuration]" }
func (ExactConfig) GoString() string            { return "[private exact Platega configuration]" }
func (*ExactPlatega) String() string            { return "[private exact Platega adapter]" }
func (*ExactPlatega) GoString() string          { return "[private exact Platega adapter]" }
func (p *ExactPlatega) Scope() (string, string) { return "platega", p.cfg.MerchantID }

type CheckoutMethod struct {
	ID    int    `json:"id"`
	Label string `json:"label"`
}

var plategaMethods = []CheckoutMethod{
	{2, "СБП"}, {11, "Банковская карта"}, {13, "Криптовалюта"},
	{12, "Международная карта"}, {14, "SberPay"}, {3, "ЕРИП"}, {5, "Белкарт"},
}

func knownPlategaMethod(id int) bool {
	for _, method := range plategaMethods {
		if method.ID == id {
			return true
		}
	}
	return false
}

func (p *ExactPlatega) PaymentMethods() []CheckoutMethod {
	enabled := p.cfg.Capabilities.PaymentMethods
	if len(enabled) == 0 {
		enabled = []int{2}
	}
	methods := make([]CheckoutMethod, 0, len(enabled))
	for _, method := range plategaMethods {
		for _, id := range enabled {
			if method.ID == id {
				methods = append(methods, method)
				break
			}
		}
	}
	return methods
}

func providerMethod(id int) int {
	if id == 0 {
		return 2
	}
	return id
}

func invoiceExpiry(value string, started time.Time) time.Time {
	parts := strings.Split(value, ":")
	if len(parts) != 3 {
		return time.Time{}
	}
	h, he := strconv.Atoi(parts[0])
	m, me := strconv.Atoi(parts[1])
	sec, se := strconv.Atoi(parts[2])
	if he != nil || me != nil || se != nil || h < 0 || h > 168 || m < 0 || m > 59 || sec < 0 || sec > 59 {
		return time.Time{}
	}
	return started.Add(time.Duration(h*3600+m*60+sec) * time.Second)
}

func exactID(value string) bool {
	v, err := uuid.Parse(value)
	return err == nil && v != uuid.Nil && v.String() == value
}

type ExactContext struct {
	OrderID         string    `json:"order_id"`
	OwnerID         string    `json:"owner_id"`
	AttemptID       string    `json:"attempt_id"`
	SnapshotHash    string    `json:"snapshot_hash"`
	AmountMinor     int64     `json:"amount_minor"`
	Currency        string    `json:"currency"`
	AccountRevision int64     `json:"account_revision"`
	ValidUntil      time.Time `json:"valid_until"`
	PaymentMethod   int       `json:"payment_method,omitempty"`
}

func (e ExactContext) valid() bool {
	_, err := hex.DecodeString(e.SnapshotHash)
	return (e.PaymentMethod == 0 || knownPlategaMethod(e.PaymentMethod)) && exactID(e.OrderID) && exactID(e.OwnerID) && exactID(e.AttemptID) && len(e.SnapshotHash) == 64 && err == nil && strings.ToLower(e.SnapshotHash) == e.SnapshotHash && e.AccountRevision > 0 && !e.ValidUntil.IsZero() && e.ValidUntil.Location() == time.UTC && e.AmountMinor > 0 && e.AmountMinor <= integration.JSMaxSafeMinor && e.Currency == "RUB"
}

type referenceBody struct {
	Version    int          `json:"version"`
	KeyID      string       `json:"key_id"`
	MerchantID string       `json:"merchant_id"`
	Context    ExactContext `json:"context"`
}

func (p *ExactPlatega) reference(e ExactContext) (string, error) {
	if !e.valid() {
		return "", ErrExactConfig
	}
	body, _ := json.Marshal(referenceBody{1, p.cfg.CurrentPayloadKey, p.cfg.MerchantID, e})
	mac := hmac.New(sha256.New, p.cfg.PayloadKeys[p.cfg.CurrentPayloadKey])
	mac.Write([]byte("fusion-platega-reference-v1\x00"))
	mac.Write(body)
	reference := "p1." + base64.RawURLEncoding.EncodeToString(body) + "." + hex.EncodeToString(mac.Sum(nil))
	if len(reference) > PlategaPayloadMaxBytes {
		return "", ErrExactConfig
	}
	return reference, nil
}
func (p *ExactPlatega) verifyReference(value string, e ExactContext) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] != "p1" || len(value) > PlategaPayloadMaxBytes {
		return false
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	tag, err := hex.DecodeString(parts[2])
	if err != nil || len(tag) != 32 {
		return false
	}
	var r referenceBody
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil {
		return false
	}
	canonical, _ := json.Marshal(r)
	if !bytes.Equal(body, canonical) || r.Version != 1 || r.MerchantID != p.cfg.MerchantID || r.Context != e {
		return false
	}
	key, ok := p.cfg.PayloadKeys[r.KeyID]
	if !ok {
		return false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("fusion-platega-reference-v1\x00"))
	mac.Write(body)
	return hmac.Equal(tag, mac.Sum(nil))
}

// Ready performs no network IO. Synthetic capabilities never become external
// proof: live create/status stays closed unless explicitly authorized AND the
// external merchant capability gate accepts the configured operating bounds.
func (p *ExactPlatega) Ready(e ExactContext) error {
	// Read-only authorization never permits a provider create. Full live
	// checkout remains behind the separate external capability gate.
	if !p.cfg.Fixture && !p.cfg.TestInvoice.matches(e) && (!p.cfg.LiveOperationsAuthorized || p.cfg.Capabilities.CheckExternalCheckout() != "verified_external_checkout") {
		return ErrLiveFinancialDisabled
	}
	if e.PaymentMethod != 0 {
		allowed := false
		for _, method := range p.PaymentMethods() {
			if method.ID == e.PaymentMethod {
				allowed = true
				break
			}
		}
		if !allowed {
			return ErrExactConfig
		}
	}
	if err := p.readyLookup(e); err != nil {
		return err
	}
	reference, err := p.reference(e)
	if err != nil {
		return err
	}
	c := p.cfg.Capabilities
	if c.Provider != "platega" || c.Merchant != p.cfg.MerchantID || (c.CheckLocalQuote(e.AmountMinor, reference) != "payable_in_fixture" && (p.cfg.Fixture || !p.cfg.TestInvoice.matches(e))) {
		return ErrExactConfig
	}
	return nil
}

// Reading an existing transaction must not be rejected by changed price/ref
// limits. It still requires valid frozen context, merchant and external gate.
func (p *ExactPlatega) readyLookup(e ExactContext) error {
	if !e.valid() {
		return ErrExactConfig
	}
	if !p.cfg.Fixture {
		if !p.cfg.LiveReadOnlyAuthorized && (!p.cfg.LiveOperationsAuthorized || p.cfg.Capabilities.CheckExternalCheckout() != "verified_external_checkout") {
			return ErrLiveFinancialDisabled
		}
	}
	return nil
}

// Exact decimal conversion accepts JSON numbers, including bounded exponent
// notation, but rejects fractional kopecks, negatives, zero and overflow.
func exactMinor(raw json.RawMessage) (int64, error) { return exactAmount(raw, false) }
func exactAmount(raw json.RawMessage, allowZero bool) (int64, error) {
	if len(raw) == 0 || len(raw) > 128 {
		return 0, ErrExactResponse
	}
	value := string(raw)
	if !regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`).MatchString(value) {
		return 0, ErrExactResponse
	}
	if at := strings.IndexAny(value, "eE"); at >= 0 {
		n, err := strconv.Atoi(value[at+1:])
		if err != nil || n < -1024 || n > 1024 {
			return 0, ErrExactResponse
		}
	}
	ratio, ok := new(big.Rat).SetString(value)
	if !ok {
		return 0, ErrExactResponse
	}
	ratio.Mul(ratio, big.NewRat(100, 1))
	if !ratio.IsInt() || !ratio.Num().IsInt64() {
		return 0, ErrExactResponse
	}
	minor := ratio.Num().Int64()
	if minor < 0 || (!allowZero && minor == 0) || minor > integration.JSMaxSafeMinor {
		return 0, ErrExactResponse
	}
	return minor, nil
}
func minorJSON(n int64) json.Number {
	return json.Number(strconv.FormatInt(n/100, 10) + "." + strconv.FormatInt(100+n%100, 10)[1:])
}

type ExactProviderError struct {
	Rejected   bool
	HTTPStatus int
	Reference  string
}

func (e *ExactProviderError) Error() string {
	if e.Rejected {
		return "platega_definite_rejection"
	}
	return "platega_ambiguous_outcome"
}
func (p *ExactPlatega) send(ctx context.Context, method, path string, body any) (int, []byte, error) {
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			return 0, nil, ErrExactConfig
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, p.cfg.Endpoint+path, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, ErrExactConfig
	}
	request.Header.Set("X-MerchantId", p.cfg.MerchantID)
	request.Header.Set("X-Secret", p.cfg.Secret)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Accept-Encoding", "identity")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := p.http.Do(request)
	if err != nil {
		return 0, nil, &ExactProviderError{}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil || len(data) > 65536 {
		return response.StatusCode, nil, &ExactProviderError{HTTPStatus: response.StatusCode}
	}
	if response.StatusCode != 200 {
		return response.StatusCode, data, &ExactProviderError{HTTPStatus: response.StatusCode}
	}
	if response.Header.Get("Content-Type") != "application/json" && !strings.HasPrefix(response.Header.Get("Content-Type"), "application/json;") {
		return response.StatusCode, nil, ErrExactResponse
	}
	return response.StatusCode, data, nil
}
func (p *ExactPlatega) validPayURL(value string) bool {
	u, err := url.Parse(value)
	// Platega's hosted payment domain can vary per merchant and may change.
	// The URL is trusted only because it came from the authenticated create
	// response; keep protocol and URL-shape checks, but do not pin its host.
	return err == nil && u.Scheme == "https" && u.Opaque == "" && u.Hostname() != "" && u.User == nil && len(value) <= 8192 && !strings.ContainsAny(value, "\\\r\n\t ")
}

func exactHTTPSOrigin(value string) (string, error) {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") || strings.ContainsAny(u.Host, "*\\\r\n ") {
		return "", ErrExactConfig
	}
	if port := u.Port(); port != "" {
		n, parseErr := strconv.Atoi(port)
		if parseErr != nil || n < 1 || n > 65535 {
			return "", ErrExactConfig
		}
	}
	return "https://" + u.Host, nil
}

type ExactStatus struct {
	producer        *ExactPlatega
	simulatedPaidAt *time.Time
	expiresAt       time.Time
	state           string
	transaction     string
	merchant        string
	expected        ExactContext
	verified        bool
	validURL        func(string) bool
	refunds         []verifiedRefund
}

type verifiedRefund struct {
	ID, Status, Currency string
	Amount               json.RawMessage
	CompletedAt          *time.Time
}

// RefundCompletion returns a provider-supplied timestamp only when the
// authenticated transaction response binds the same refund ID, amount and currency.
// VerifiedRefundOperation requires operation-level GET evidence. A partial
// refund cannot be inferred from the transaction status or callback amount.
func (s ExactStatus) VerifiedRefundOperation(id string, amount int64, currency string) (time.Time, error) {
	if len(s.refunds) == 0 {
		return time.Time{}, ErrExactResponse
	}
	return s.RefundCompletion(id, amount, currency)
}

func (s ExactStatus) RefundCompletion(id string, amount int64, currency string) (time.Time, error) {
	if !s.verified || !exactID(id) || amount <= 0 || currency != s.expected.Currency {
		return time.Time{}, ErrExactResponse
	}
	if len(s.refunds) == 0 {
		return time.Time{}, nil
	}
	var found *verifiedRefund
	for i := range s.refunds {
		if s.refunds[i].ID != id {
			continue
		}
		if found != nil {
			return time.Time{}, ErrExactResponse
		}
		found = &s.refunds[i]
	}
	if found == nil {
		return time.Time{}, ErrExactResponse
	}
	minor, err := exactMinor(found.Amount)
	if err != nil || minor != amount || found.Currency != currency || found.Status != "Succeeded" {
		return time.Time{}, ErrExactResponse
	}
	if found.CompletedAt == nil || found.CompletedAt.IsZero() {
		return time.Time{}, nil
	}
	return found.CompletedAt.UTC(), nil
}

func (s ExactStatus) State() string {
	if !s.verified {
		return "unverified"
	}
	return s.state
}

// The local simulator makes CANCELED terminal. A real PSP observation is not
// accepted as terminal no-charge proof by this path.
func (s ExactStatus) IsSyntheticCancellation() bool {
	return s.State() == "CANCELED" && s.producer != nil && s.producer.cfg.Fixture &&
		s.producer.cfg.Capabilities.Scope == "synthetic" && s.merchant == LocalSimulatorMerchant
}

func (s ExactStatus) Invoice(payURL string) (recovery.Invoice, error) {
	if !s.verified || s.validURL == nil || !s.validURL(payURL) {
		return recovery.Invoice{}, ErrExactResponse
	}
	e := s.expected
	return recovery.Invoice{Provider: "platega", Merchant: s.merchant, OrderID: e.OrderID, OwnerID: e.OwnerID, SnapshotHash: e.SnapshotHash, AmountMinor: e.AmountMinor, Currency: e.Currency, ExternalTx: s.transaction, PayURL: payURL, ExpiresAt: s.expiresAt}, nil
}
func (p *ExactPlatega) Lookup(ctx context.Context, e ExactContext, transaction string) (ExactStatus, error) {
	if err := p.readyLookup(e); err != nil {
		return ExactStatus{}, err
	}
	if !exactID(transaction) {
		return ExactStatus{}, ErrExactConfig
	}
	started := time.Now().UTC()
	_, raw, err := p.send(ctx, http.MethodGet, "/transaction/"+transaction, nil)
	if err != nil {
		return ExactStatus{}, err
	}
	// expiresIn may be absent/empty. Neither it nor metadata, commission or the
	// payment page timer proves expiry, payer binding or the amount collected.
	var response struct {
		PaidAt                                                               *time.Time
		ID, Status, MerchantID, MechantID, Payload, PaymentMethod, ExpiresIn string
		PaymentDetails                                                       struct {
			Amount   json.RawMessage
			Currency string
		}
		Refunds []struct {
			RefundOperationID string          `json:"refundOperationId"`
			Status            string          `json:"status"`
			Currency          string          `json:"currency"`
			Amount            json.RawMessage `json:"amount"`
			CompletedAt       *time.Time      `json:"completedAt"`
		} `json:"refunds"`
	}
	if recovery.ValidateJSONStructure(raw) != nil || json.Unmarshal(raw, &response) != nil {
		return ExactStatus{}, ErrExactResponse
	}
	merchant := response.MerchantID
	if merchant == "" {
		merchant = response.MechantID
	}
	if response.MechantID != "" && response.MechantID != merchant {
		return ExactStatus{}, ErrExactResponse
	}
	amount, err := exactMinor(response.PaymentDetails.Amount)
	if err != nil || response.ID != transaction || merchant != p.cfg.MerchantID || response.PaymentDetails.Currency != e.Currency || amount != e.AmountMinor || (response.PaymentMethod == "" || (providerMethod(e.PaymentMethod) == 2) != (response.PaymentMethod == "SBPQR")) || !p.verifyReference(response.Payload, e) {
		return ExactStatus{}, ErrExactResponse
	}
	switch response.Status {
	case "PENDING", "CONFIRMED", "CANCELED", "CHARGEBACKED", "PARTIALLY_REFUNDED", "DISPUTED":
	default:
		return ExactStatus{}, ErrExactResponse
	}
	var simulated *time.Time
	if p.cfg.Fixture && p.cfg.Capabilities.Scope == "synthetic" && p.cfg.MerchantID == LocalSimulatorMerchant && response.PaidAt != nil {
		at := response.PaidAt.UTC()
		simulated = &at
	}
	refunds := make([]verifiedRefund, 0, len(response.Refunds))
	for _, r := range response.Refunds {
		refunds = append(refunds, verifiedRefund{ID: r.RefundOperationID, Status: r.Status, Currency: r.Currency, Amount: r.Amount, CompletedAt: r.CompletedAt})
	}
	return ExactStatus{producer: p, simulatedPaidAt: simulated, expiresAt: invoiceExpiry(response.ExpiresIn, started), state: response.Status, transaction: transaction, expected: e, verified: true, merchant: p.cfg.MerchantID, validURL: p.validPayURL, refunds: refunds}, nil
}

// CancelUnpaid is implemented by the opt-in simulator. The live Platega
// transaction cancel endpoint initiates a refund of a paid transaction.
func (p *ExactPlatega) CancelUnpaid(ctx context.Context, e ExactContext, transaction string) (ExactStatus, error) {
	if !p.cfg.SyntheticUnpaidCancellation {
		return ExactStatus{}, ErrLiveFinancialDisabled
	}
	existing, err := p.Lookup(ctx, e, transaction)
	if err != nil || existing.State() != "PENDING" {
		return existing, err
	}
	if _, _, err = p.send(ctx, http.MethodPost, "/__sim/transactions/"+transaction+"/CANCELED", nil); err != nil {
		return ExactStatus{}, err
	}
	return p.Lookup(ctx, e, transaction)
}

// Observe runs immediately after a bounded, authenticated create response ID
// and URL are validated, before follow-up GET. It must persist the observed ID
// even when lookup subsequently fails; it is NOT payment/ownership proof.
// ReadyCustomer resolves and validates the invoice contact before provider
// dispatch, so a missing address cannot create an ambiguous external attempt.
func (p *ExactPlatega) ReadyCustomer(ctx context.Context, e ExactContext) (string, error) {
	var customerEmail string
	if p.cfg.CustomerEmail != nil {
		var err error
		customerEmail, err = p.cfg.CustomerEmail(ctx, e.OwnerID)
		if err != nil {
			if errors.Is(err, ErrCustomerEmailRequired) {
				return "", ErrCustomerEmailRequired
			}
			return "", ErrExactConfig
		}
		if !validCustomerEmail(customerEmail) {
			return "", ErrExactConfig
		}
	} else if !p.cfg.Fixture {
		return "", ErrExactConfig
	}
	return customerEmail, nil
}

func validCustomerEmail(customerEmail string) bool {
	address, err := mail.ParseAddress(customerEmail)
	return err == nil && address.Address == customerEmail && address.Name == "" && len(customerEmail) <= 254 && !strings.ContainsAny(customerEmail, "\r\n")
}

func (p *ExactPlatega) Create(ctx context.Context, e ExactContext, observe func(string, string, time.Time) error) (recovery.Invoice, error) {
	if err := p.Ready(e); err != nil {
		return recovery.Invoice{}, err
	}
	customerEmail, err := p.ReadyCustomer(ctx, e)
	if err != nil {
		return recovery.Invoice{}, err
	}
	return p.CreateWithCustomer(ctx, e, customerEmail, observe)
}

// CreateWithCustomer reuses the verified preflight value so a profile change
// between local claim and provider dispatch cannot create a false ambiguous
// result before the HTTP request is sent.
func (p *ExactPlatega) CreateWithCustomer(ctx context.Context, e ExactContext, customerEmail string, observe func(string, string, time.Time) error) (recovery.Invoice, error) {
	if err := p.Ready(e); err != nil {
		return recovery.Invoice{}, err
	}
	if observe == nil || (p.cfg.CustomerEmail != nil && !validCustomerEmail(customerEmail)) || (p.cfg.CustomerEmail == nil && !p.cfg.Fixture) {
		return recovery.Invoice{}, ErrExactConfig
	}
	reference, _ := p.reference(e)
	request := struct {
		PaymentMethod  int `json:"paymentMethod"`
		PaymentDetails struct {
			Amount   json.Number `json:"amount"`
			Currency string      `json:"currency"`
		} `json:"paymentDetails"`
		Description string `json:"description"`
		Return      string `json:"return,omitempty"`
		FailedURL   string `json:"failedUrl,omitempty"`
		Payload     string `json:"payload"`
		Metadata    struct {
			UserID    string `json:"userId"`
			UserEmail string `json:"user_email,omitempty"`
		} `json:"metadata"`
	}{PaymentMethod: providerMethod(e.PaymentMethod), Description: "VPN subscription", Payload: reference, Return: p.cfg.ReturnURL, FailedURL: p.cfg.FailedURL}
	if p.cfg.OrderReturnOrigin != "" {
		target, err := OrderReturnURL(p.cfg.OrderReturnOrigin, p.cfg.AllowedReturnOrigins, e.OrderID)
		if err != nil {
			return recovery.Invoice{}, err
		}
		request.Return = target
		request.FailedURL = target
	}
	request.PaymentDetails.Amount = minorJSON(e.AmountMinor)
	request.PaymentDetails.Currency = e.Currency
	request.Metadata.UserID = e.OwnerID
	request.Metadata.UserEmail = customerEmail
	if !p.cfg.Fixture && p.cfg.TestInvoice != nil {
		if !p.cfg.TestInvoice.matches(e) || !p.cfg.TestInvoice.used.CompareAndSwap(false, true) {
			return recovery.Invoice{}, ErrLiveFinancialDisabled
		}
		if err := p.cfg.TestInvoice.consume(ctx, e); err != nil {
			return recovery.Invoice{}, ErrLiveFinancialDisabled
		}
	}
	started := time.Now().UTC()
	status, raw, err := p.send(ctx, http.MethodPost, "/transaction/process", request)
	if err != nil {
		// A configured, separately verified no-side-effect policy is required even
		// for HTTP400. Unknown/malformed/partial responses remain ambiguous.
		if status == 400 && p.cfg.Definitive400EvidenceRef != "" {
			var failure struct {
				StatusCode    int    `json:"statusCode"`
				TransactionID string `json:"transactionId"`
			}
			if recovery.ValidateJSONStructure(raw) == nil && json.Unmarshal(raw, &failure) == nil && failure.StatusCode == 400 && failure.TransactionID == "" {
				return recovery.Invoice{}, &ExactProviderError{Rejected: true, HTTPStatus: 400, Reference: p.cfg.Definitive400EvidenceRef}
			}
		}
		return recovery.Invoice{}, err
	}
	if p.cfg.TestLostCreateResponse {
		// Explicit one-shot test: the provider accepted the request, but Fusion
		// deliberately loses the response and must recover from provider export.
		return recovery.Invoice{}, context.DeadlineExceeded
	}
	var response struct{ TransactionID, Redirect, MerchantID, Status, ExpiresIn string }
	if recovery.ValidateJSONStructure(raw) != nil || json.Unmarshal(raw, &response) != nil || !exactID(response.TransactionID) || response.MerchantID != p.cfg.MerchantID || !p.validPayURL(response.Redirect) {
		return recovery.Invoice{}, ErrExactResponse
	}
	expiry := invoiceExpiry(response.ExpiresIn, started)
	if err = observe(response.TransactionID, response.Redirect, expiry); err != nil {
		return recovery.Invoice{}, err
	}
	if response.Status != "PENDING" {
		return recovery.Invoice{}, ErrExactResponse
	}
	verified, err := p.Lookup(ctx, e, response.TransactionID)
	if err != nil {
		return recovery.Invoice{}, err
	}
	if verified.State() != "PENDING" {
		return recovery.Invoice{}, ErrExactResponse
	}
	if !expiry.IsZero() && (verified.expiresAt.IsZero() || expiry.Before(verified.expiresAt)) {
		verified.expiresAt = expiry
	}
	return verified.Invoice(response.Redirect)
}

// Reject duplicate auth headers; reuse the existing constant-time comparison.
func (p *ExactPlatega) ValidateWebhook(r *http.Request) bool {
	if len(r.Header.Values("X-Secret")) != 1 || len(r.Header.Values("X-MerchantId")) != 1 {
		return false
	}
	return (&PlategaProvider{mID: p.cfg.MerchantID, secret: p.cfg.Secret}).ValidateWebhook(r)
}

// IsTestContext is server configuration, never a field supplied by a customer.
func (p *ExactPlatega) IsTestContext(e ExactContext) bool {
	return p != nil && (p.cfg.Fixture || p.cfg.TestInvoice != nil && p.cfg.TestInvoice.context == e)
}
