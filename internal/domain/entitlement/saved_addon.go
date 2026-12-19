package entitlement

import (
	"remnawave-fusion/internal/domain/billing"
)

// AddonQuoteSnapshot is the existing quote's value representation. Restoration
// authenticates no caller/payment. SQL must bind owner, source, saved revision,
// cap and paid fact under its account lock before using ApplyAddon.
type AddonQuoteSnapshot = quoteSnapshot

func (q Quote) Snapshot() AddonQuoteSnapshot { return q.snapshot }
func RestoreAddonQuoteFromServer(s AddonQuoteSnapshot) (Quote, error) {
	if s.AccountID == "" || s.OrderID == "" || s.PeriodRef == "" || s.Revision < 0 || s.Quantity <= 0 || s.OriginalCap < 3 || s.CreatedAt.IsZero() || s.PeriodEnd.IsZero() || !s.ValidUntil.After(s.CreatedAt) || s.ValidUntil.After(s.PeriodEnd) {
		return Quote{}, InvalidInput
	}
	remaining := s.PeriodEnd.Sub(s.CreatedAt)
	if remaining <= 0 || !s.CreatedAt.Add(remaining).Equal(s.PeriodEnd) {
		return Quote{}, InvalidInput
	}
	terms, err := TermsFromServer(s.Terms)
	if err != nil {
		return Quote{}, err
	}
	calc, err := billing.AmountForDuration(terms, 0, s.Quantity, remaining)
	if err != nil {
		return Quote{}, err
	}
	if calc != s.Calculation || calc.Decision != "ready" {
		return Quote{}, Code("quote_mismatch")
	}
	s.CreatedAt = utc(s.CreatedAt)
	s.ValidUntil = utc(s.ValidUntil)
	s.PeriodEnd = utc(s.PeriodEnd)
	return Quote{snapshot: s}, nil
}
