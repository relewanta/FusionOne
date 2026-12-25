package v1candidate

import (
	"context"
	"errors"
	"reflect"
	"time"

	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
)

// The concrete adapter's verified status has private fields; a client DTO or
// capsule cannot manufacture a verified provider lookup through this interface.
type CheckoutTransport interface {
	Scope() (string, string)
	Ready(payment.ExactContext) error
	Create(context.Context, payment.ExactContext, func(string, string, time.Time) error) (recovery.Invoice, error)
	Lookup(context.Context, payment.ExactContext, string) (payment.ExactStatus, error)
}

var ErrCheckoutNotSent = errors.New("checkout_not_sent")

const providerCreateDeadline = 30 * time.Second
const checkoutDispatchWindow = 2 * providerCreateDeadline

type Checkout struct {
	journal         *AttemptJournal
	guard           *recovery.Guard
	provider        CheckoutTransport
	snapshotRestore bool
}

func NewCheckout(j *AttemptJournal, g *recovery.Guard, p CheckoutTransport) (*Checkout, error) {
	if j == nil || g == nil || p == nil || (reflect.ValueOf(p).Kind() == reflect.Pointer && reflect.ValueOf(p).IsNil()) {
		return nil, orderdraft.ErrInvalid
	}
	return &Checkout{journal: j, guard: g, provider: p}, nil
}

// NewSnapshotCheckout retains durable local attempts and verified PSP transport
// without external capsules. It does not recover post-snapshot lost attempts or
// enable live PSP operations; provider.Ready and every local fence still apply.
func NewSnapshotCheckout(j *AttemptJournal, p CheckoutTransport) (*Checkout, error) {
	if j == nil || p == nil || (reflect.ValueOf(p).Kind() == reflect.Pointer && reflect.ValueOf(p).IsNil()) {
		return nil, orderdraft.ErrInvalid
	}
	return &Checkout{journal: j, provider: p, snapshotRestore: true}, nil
}
func (s *Checkout) paymentMethods() []payment.CheckoutMethod {
	if provider, ok := s.provider.(interface {
		PaymentMethods() []payment.CheckoutMethod
	}); ok {
		return provider.PaymentMethods()
	}
	return []payment.CheckoutMethod{{ID: 2, Label: "СБП"}}
}

func (s *Checkout) hasPaymentMethod(id int) bool {
	for _, method := range s.paymentMethods() {
		if method.ID == id {
			return true
		}
	}
	return false
}

func exactAttemptContext(a AttemptRecord) payment.ExactContext {
	p := a.Prepared.UnverifiedServerContext()
	return payment.ExactContext{OrderID: a.OrderID, OwnerID: a.OwnerID, AttemptID: a.ID, SnapshotHash: a.SnapshotHash, AmountMinor: p.AmountMinor, Currency: p.Currency, AccountRevision: p.AccountRevision, PaymentMethod: p.PaymentMethod, ValidUntil: p.ValidUntil}
}
func recoveryAttempt(a AttemptRecord) recovery.Attempt {
	return recovery.Attempt{ID: a.ID, Provider: a.Provider, Merchant: a.Merchant, CreatedAt: a.CreatedAt}
}
func persistContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
}
func (s *Checkout) Open(ctx context.Context, c AttemptCommand) (recovery.Invoice, error) {
	provider, merchant := s.provider.Scope()
	if c.Provider != provider || c.Merchant != merchant {
		return recovery.Invoice{}, ErrAttemptScope
	}
	d, err := s.journal.drafts.Read(ctx, c.OrderID, c.OwnerID)
	if err != nil {
		return recovery.Invoice{}, err
	}
	if d.Quote.Hash() != c.SnapshotHash {
		return recovery.Invoice{}, orderdraft.ErrSelectionChanged
	}
	// Gate before any mutation. The actual merchant adapter denies live calls by
	// default AND until T004 external capability proof; local simulator is explicit.
	if err = s.provider.Ready(payment.ExactContext{OrderID: c.OrderID, OwnerID: c.OwnerID, AttemptID: c.ID, SnapshotHash: c.SnapshotHash, AmountMinor: d.Quote.Snapshot().AmountMinor, Currency: d.Quote.Snapshot().Currency, AccountRevision: d.AccountRevision, PaymentMethod: d.PaymentMethod, ValidUntil: d.ValidUntil}); err != nil {
		return recovery.Invoice{}, err
	}
	a, err := s.journal.Claim(ctx, c)
	if err != nil {
		return recovery.Invoice{}, err
	}
	if testProvider, ok := s.provider.(interface {
		IsTestContext(payment.ExactContext) bool
	}); ok && testProvider.IsTestContext(exactAttemptContext(a)) {
		if _, err = s.journal.drafts.db.ExecContext(ctx, `INSERT INTO finance_test_orders(order_id,actor) VALUES($1,'system:test_checkout') ON CONFLICT(order_id) DO NOTHING`, a.OrderID); err != nil {
			return recovery.Invoice{}, err
		}
	}
	if !a.Fresh {
		if a.State == "pending" {
			return s.Resolve(ctx, c)
		}
		if a.State == "terminal" && a.ProviderStatus == "definite_no_charge" {
			return recovery.Invoice{}, ErrProviderRejected
		}
		if a.State == "terminal" && a.ProviderStatus == "local_no_send" {
			return recovery.Invoice{}, ErrCheckoutNotSent
		}
		return recovery.Invoice{}, ErrAttemptResolution
	}
	// Validate invoice fields only for a new unsent attempt. Existing attempts
	// must still resolve from their durable provider reference if the owner later
	// changes their contact data.
	customerEmail := ""
	var preparedCustomer interface {
		ReadyCustomer(context.Context, payment.ExactContext) (string, error)
		CreateWithCustomer(context.Context, payment.ExactContext, string, func(string, string, time.Time) error) (recovery.Invoice, error)
	}
	if prepared, ok := s.provider.(interface {
		ReadyCustomer(context.Context, payment.ExactContext) (string, error)
		CreateWithCustomer(context.Context, payment.ExactContext, string, func(string, string, time.Time) error) (recovery.Invoice, error)
	}); ok {
		preparedCustomer = prepared
		if customerEmail, err = prepared.ReadyCustomer(ctx, exactAttemptContext(a)); err != nil {
			repair, cancel := persistContext(ctx)
			defer cancel()
			if persist := s.journal.abortUnsent(repair, c); persist != nil {
				return recovery.Invoice{}, ErrAttemptResolution
			}
			return recovery.Invoice{}, err
		}
	}
	entered := false
	var providerErr error
	create := func(callCtx context.Context, _ recovery.Attempt) (recovery.Invoice, error) {
		// Check under account/order locks immediately before the transport. Any
		// change after that still requires late-money applicability checks (T024).
		// Exact Platega clients allow a 30s transport timeout. A shorter wrapper
		// deadline could cancel after the provider committed the invoice but
		// before its response (and payment URL) reached the durable journal.
		callCtx, cancelCreate := context.WithTimeout(callCtx, providerCreateDeadline)
		defer cancelCreate()
		if err := s.journal.admitCreate(callCtx, c); err != nil {
			providerErr = err
			return recovery.Invoice{}, err
		}
		entered = true
		observe := func(transaction, payURL string, expiresAt time.Time) error {
			repair, cancel := persistContext(callCtx)
			defer cancel()
			// SQL observation first retains ID even on vault outage; Guard observation
			// before GET/URL makes a successful supplement independent of later ACKs.
			sqlErr := s.journal.RecordObserved(repair, c, transaction, payURL, expiresAt)
			var vaultErr error
			if !s.snapshotRestore {
				vaultErr = s.guard.Observe(repair, a.Prepared, recoveryAttempt(a), transaction)
			}
			if sqlErr != nil {
				return sqlErr
			}
			return vaultErr
		}
		var v recovery.Invoice
		var err error
		if preparedCustomer != nil {
			v, err = preparedCustomer.CreateWithCustomer(callCtx, exactAttemptContext(a), customerEmail, observe)
		} else {
			v, err = s.provider.Create(callCtx, exactAttemptContext(a), observe)
		}
		providerErr = err
		return v, err
	}
	var invoice recovery.Invoice
	if s.snapshotRestore {
		invoice, err = create(ctx, recoveryAttempt(a))
	} else {
		invoice, err = s.guard.Create(ctx, a.Prepared, recoveryAttempt(a), create)
	}
	repair, cancel := persistContext(ctx)
	defer cancel()
	if err != nil {
		if !entered {
			if persist := s.journal.abortUnsent(repair, c); persist != nil {
				return recovery.Invoice{}, ErrAttemptResolution
			}
			if providerErr != nil {
				return recovery.Invoice{}, providerErr
			}
			return recovery.Invoice{}, err
		}
		var typed *payment.ExactProviderError
		if errors.As(providerErr, &typed) && typed.Rejected {
			f := noChargeFromAttempt(a, typed.Reference)
			if persist := s.journal.MarkRejected(repair, c, f); persist == nil {
				return recovery.Invoice{}, ErrProviderRejected
			}
		}
		_ = s.journal.MarkUnknown(repair, c)
		return recovery.Invoice{}, ErrAttemptResolution
	}
	if err = s.journal.RecordCreated(repair, c, invoice); err != nil {
		return recovery.Invoice{}, ErrAttemptResolution
	}
	if err = s.journal.checkApplicability(repair, c, false); err != nil {
		return recovery.Invoice{}, err
	}
	latest, err := s.journal.Read(repair, c.ID, c.OwnerID)
	if err != nil || latest.State != "pending" {
		return recovery.Invoice{}, ErrAttemptResolution
	}
	return invoice, nil
}
func noChargeFromAttempt(a AttemptRecord, reference string) NoChargeFact {
	v := a.Prepared.UnverifiedServerContext()
	return NoChargeFact{Provider: a.Provider, Merchant: a.Merchant, OrderID: a.OrderID, OwnerID: a.OwnerID, AttemptID: a.ID, SnapshotHash: a.SnapshotHash, AmountMinor: v.AmountMinor, Currency: v.Currency, Reference: reference, Origin: "verified_create_rejection", Confirmed: true}
}

// Resolve uses known ID and saved private URL; never guesses a payment URL or
// reissues create. Unknown ID requires original operator/registry proof (T023).
func (s *Checkout) Resolve(ctx context.Context, c AttemptCommand) (recovery.Invoice, error) {
	a, err := s.journal.Read(ctx, c.ID, c.OwnerID)
	if err != nil {
		return recovery.Invoice{}, err
	}
	if !sameAttempt(a, c) {
		return recovery.Invoice{}, ErrAttemptScope
	}
	provider, merchant := s.provider.Scope()
	if a.Provider != provider || a.Merchant != merchant {
		return recovery.Invoice{}, ErrAttemptScope
	}
	if a.State == "terminal" || a.ExternalTx == "" || a.payURL == "" {
		return recovery.Invoice{}, ErrAttemptResolution
	}
	if err = s.journal.checkApplicability(ctx, c, false); err != nil {
		return recovery.Invoice{}, err
	}
	resume := func(callCtx context.Context, _ recovery.Attempt) (recovery.Invoice, error) {
		verified, err := s.provider.Lookup(callCtx, exactAttemptContext(a), a.ExternalTx)
		if err != nil || verified.State() != "PENDING" {
			return recovery.Invoice{}, ErrAttemptResolution
		}
		return verified.Invoice(a.payURL)
	}
	var invoice recovery.Invoice
	if s.snapshotRestore {
		invoice, err = resume(ctx, recoveryAttempt(a))
	} else {
		invoice, err = s.guard.Resolve(ctx, a.Prepared, recoveryAttempt(a), resume)
	}
	if err != nil {
		return recovery.Invoice{}, ErrAttemptResolution
	}
	repair, cancel := persistContext(ctx)
	defer cancel()
	if err = s.journal.RecordCreated(repair, c, invoice); err != nil {
		return recovery.Invoice{}, ErrAttemptResolution
	}
	if err = s.journal.checkApplicability(repair, c, false); err != nil {
		return recovery.Invoice{}, err
	}
	latest, err := s.journal.Read(repair, c.ID, c.OwnerID)
	if err != nil || latest.State != "pending" {
		return recovery.Invoice{}, ErrAttemptResolution
	}
	return invoice, nil
}
