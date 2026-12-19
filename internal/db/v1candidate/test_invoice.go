package v1candidate

import (
	"context"

	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
)

// NewTestInvoiceCheckout binds the owner-authorized test to one existing
// server-priced draft. It does not publish any purchase route or resume sales.
// All normal journal, recovery-hold and sales-admission fences still apply.
func NewTestInvoiceCheckout(ctx context.Context, j *AttemptJournal, guard *recovery.Guard, c AttemptCommand, cfg payment.ExactConfig) (*Checkout, error) {
	if j == nil || !j.drafts.requireConsent || c.Provider != "platega" || c.Merchant != cfg.MerchantID || cfg.Fixture || cfg.TestInvoice != nil || !cfg.LiveReadOnlyAuthorized {
		return nil, orderdraft.ErrInvalid
	}
	d, err := j.drafts.Read(ctx, c.OrderID, c.OwnerID)
	if err != nil {
		return nil, err
	}
	q := d.Quote.Snapshot()
	if d.Quote.Hash() != c.SnapshotHash || q.AmountMinor != 100 || q.Currency != "RUB" {
		return nil, orderdraft.ErrInvalid
	}
	e := payment.ExactContext{OrderID: c.OrderID, OwnerID: c.OwnerID, AttemptID: c.ID, SnapshotHash: c.SnapshotHash, AmountMinor: q.AmountMinor, Currency: q.Currency, AccountRevision: d.AccountRevision, ValidUntil: d.ValidUntil}
	authorization, err := payment.NewTestInvoiceAuthorization(e, func(ctx context.Context, e payment.ExactContext) error {
		return j.ConsumeTestInvoice(ctx, c, e)
	})
	if err != nil {
		return nil, err
	}
	cfg.TestInvoice = authorization
	cfg.CustomerEmail = func(ctx context.Context, owner string) (string, error) {
		return testInvoiceCustomerEmail(ctx, j, c, owner)
	}
	p, err := payment.NewExactPlatega(cfg)
	if err != nil {
		return nil, err
	}
	if guard == nil {
		return NewSnapshotCheckout(j, p)
	}
	return NewCheckout(j, guard, p)
}

func testInvoiceCustomerEmail(ctx context.Context, j *AttemptJournal, c AttemptCommand, owner string) (string, error) {
	if owner != c.OwnerID {
		return "", ErrAttemptScope
	}
	a, err := j.Read(ctx, c.ID, owner)
	if err != nil || !sameAttempt(a, c) {
		return "", ErrAttemptScope
	}
	mapping := a.Prepared.UnverifiedServerContext().Mapping
	if mapping.VerifiedEmail != "" {
		return CanonicalEmail(mapping.VerifiedEmail)
	}
	if mapping.TelegramID > 0 {
		// The private test account is operator-created, not a real Telegram
		// assertion. Use its stable Fusion customer ID as Platega permits for
		// shops that do not collect the buyer's email.
		return owner + "@mail.ru", nil
	}
	return "", ErrIdentity
}
