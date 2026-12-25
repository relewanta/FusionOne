package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/billing"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

func (s *PurchaseQuotes) WithCheckout(c *Checkout) (*PurchaseQuotes, error) {
	if c == nil || c.journal.drafts != s.reads.drafts {
		return nil, orderdraft.ErrInvalid
	}
	returns, ok := c.provider.(interface{ OwnsOrderReturns() bool })
	if !ok || !returns.OwnsOrderReturns() {
		return nil, orderdraft.ErrInvalid
	}
	return &PurchaseQuotes{reads: s.reads, checkout: c}, nil
}
func (s *PurchaseQuotes) PaymentsBound() bool { return s != nil && s.checkout != nil }

// Only an explicit owner action on a saved immutable draft may open PSP. Stable
// first-attempt identity + existing journal locks fence concurrent/restarted POSTs.
// All other states are read/resume only: no new attempt or automatic abandonment.
func (s *PurchaseQuotes) Open(ctx context.Context, owner, id, hash string) (orderdto.ReadView, error) {
	if actor.FromContext(ctx).Authorize(actor.Self, owner) != nil {
		return orderdto.ReadView{}, actor.ErrForbidden
	}
	if err := s.reads.drafts.checkConsent(ctx, owner); err != nil {
		return orderdto.ReadView{}, err
	}
	if s.checkout == nil {
		return orderdto.ReadView{}, ErrCheckoutNotSent
	}
	d, err := s.reads.drafts.Read(ctx, id, owner)
	if err != nil {
		return orderdto.ReadView{}, err
	}
	if hash != d.Quote.Hash() {
		return orderdto.ReadView{}, orderdraft.ErrSelectionChanged
	}
	if d.Status != "draft" {
		return s.reads.Read(ctx, owner, id)
	}
	provider, merchant := s.checkout.provider.Scope()
	attempt := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:first-public-checkout:"+id)).String()
	_, err = s.checkout.Open(ctx, AttemptCommand{ID: attempt, OrderID: id, OwnerID: owner, SnapshotHash: hash, Provider: provider, Merchant: merchant})
	if d.PaymentMethod == 0 && errors.Is(err, ErrActivePurchase) {
		active, activeErr := s.checkout.journal.ActiveForOwner(ctx, owner)
		if activeErr == nil && active.SnapshotHash == hash {
			return s.reads.Read(ctx, owner, active.OrderID)
		}
	}
	if err != nil && !errors.Is(err, ErrAttemptResolution) {
		return orderdto.ReadView{}, err
	}
	return s.reads.Read(ctx, owner, id)
}

type PurchaseOffer struct {
	ID              string `json:"id"`
	Name            string `json:"name,omitempty"`
	Description     string `json:"description,omitempty"`
	DurationDays    int64  `json:"duration_days"`
	IncludedDevices int    `json:"included_devices"`
	BaseMinor       int64  `json:"base_minor"`
	Devices         int64  `json:"devices"`
	AmountMinor     int64  `json:"amount_minor"`
}
type PurchasePackage struct {
	ID         string `json:"id"`
	Bytes      int64  `json:"bytes,string"`
	PriceMinor int64  `json:"price_minor"`
}
type PurchaseDiscount struct {
	Ref     string `json:"ref"`
	Percent int64  `json:"percent"`
}
type PurchaseOptions struct {
	SchemaVersion             int                      `json:"schema_version"`
	OwnerRef                  string                   `json:"owner_ref"`
	Conditions                orderdto.Conditions      `json:"conditions"`
	MaximumDevices            int64                    `json:"maximum_devices"`
	PaymentMethods            []payment.CheckoutMethod `json:"payment_methods,omitempty"`
	PaymentsAvailable         bool                     `json:"payments_available"`
	PaymentsUnavailableReason string                   `json:"payments_unavailable_reason,omitempty"`
	Offers                    []PurchaseOffer          `json:"offers"`
	Packages                  []PurchasePackage        `json:"packages"`
	Discounts                 []PurchaseDiscount       `json:"discounts"`
}

// PurchasePreview has no order ID, reservation, payment authority or durable
// financial state. Payable drafts still require full quote policy and PSP caps.
type PurchasePreview struct {
	SchemaVersion           int    `json:"schema_version"`
	OwnerRef                string `json:"owner_ref"`
	Kind                    string `json:"kind"`
	ProductRef              string `json:"product_ref"`
	Quantity                int64  `json:"quantity"`
	AmountMinor             int64  `json:"amount_minor"`
	BaseAmountMinor         int64  `json:"base_amount_minor"`
	ExtraDevicesAmountMinor int64  `json:"extra_devices_amount_minor"`
	Currency                string `json:"currency"`
	Revision                int64  `json:"revision"`
	DiscountPercent         int64  `json:"discount_percent,omitempty"`
	DiscountGrantRef        string `json:"discount_grant_ref,omitempty"`
}

type BypassBalance struct {
	PurchasedBytes int64
	UsedBytes      int64
	RemainingBytes int64
}

// BypassBalance reads the caller's committed R1 grant ledger. It does not
// contact the Panel/Node or infer a balance from a cached UI value.
func (s *PurchaseQuotes) BypassBalance(ctx context.Context, owner string) (BypassBalance, error) {
	if actor.FromContext(ctx).Authorize(actor.Self, owner) != nil {
		return BypassBalance{}, actor.ErrForbidden
	}
	var out BypassBalance
	err := s.reads.drafts.db.QueryRowContext(ctx, `SELECT
	 COALESCE(sum(credited_bytes),0),
	 COALESCE(sum(allocated_used_bytes),0),
	 COALESCE(sum(credited_bytes-allocated_used_bytes-refunded_unused_bytes),0)
	 FROM bypass_grants WHERE user_id=$1`, owner).Scan(&out.PurchasedBytes, &out.UsedBytes, &out.RemainingBytes)
	return out, err
}

func subscriptionDevices(conditions orderdto.Conditions, included int64) int64 {
	if conditions.NextPaid != nil {
		return max(included, conditions.NextPaid.Devices)
	}
	if conditions.Current != nil && conditions.Current.SourceKind == "paid" {
		return max(included, conditions.Current.Devices)
	}
	return included
}

func (s *PurchaseQuotes) Options(ctx context.Context, owner string) (PurchaseOptions, error) {
	conditions, err := s.reads.Conditions(ctx, owner)
	if err != nil {
		return PurchaseOptions{}, err
	}
	d := s.reads.drafts
	maximumDevices := catalog.MaximumDevices
	if d.policy.Limits.DeviceMaximumKnown && d.policy.Limits.DeviceMaximum < maximumDevices {
		maximumDevices = d.policy.Limits.DeviceMaximum
	}
	out := PurchaseOptions{SchemaVersion: 1, OwnerRef: owner, Conditions: conditions, MaximumDevices: maximumDevices, PaymentsAvailable: s.PaymentsBound(), Offers: []PurchaseOffer{}, Packages: []PurchasePackage{}, Discounts: []PurchaseDiscount{}}
	if s.PaymentsBound() {
		out.PaymentMethods = s.checkout.paymentMethods()
	}
	limitsKnown := d.policy.Limits.DeviceMaximumKnown && d.policy.Limits.PSPMaximumKnown
	if !out.PaymentsAvailable {
		out.PaymentsUnavailableReason = "payment_integration_not_configured"
	} else if !limitsKnown {
		out.PaymentsAvailable = false
		out.PaymentsUnavailableReason = "payment_limits_not_configured"
	} else {
		// Advisory UI state only; create admission still rechecks under its PG fence.
		var salesOpen, recoveryClear bool
		err = d.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sales_policy WHERE scope='all' AND mode='open'), EXISTS(SELECT 1 FROM security_recovery_state WHERE singleton AND NOT recovery_hold)`).Scan(&salesOpen, &recoveryClear)
		if err != nil {
			return out, err
		}
		out.PaymentsAvailable = salesOpen && recoveryClear
		if !salesOpen {
			out.PaymentsUnavailableReason = "sales_closed"
		} else if !recoveryClear {
			out.PaymentsUnavailableReason = "recovery_hold"
		}
	}
	reader, err := NewCatalogReader(ctx, d.db)
	if err != nil {
		return out, err
	}
	offers, err := reader.Available(ctx)
	if err != nil {
		return out, err
	}
	for _, offer := range offers {
		v := offer.Snapshot()
		var name, description string
		if err = d.db.QueryRowContext(ctx, `SELECT display_name,description FROM tariff_editor_fields WHERE tariff_id=$1`, v.OfferID).Scan(&name, &description); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		devices := subscriptionDevices(conditions, int64(offer.IncludedDevices()))
		if devices > maximumDevices {
			continue
		}
		terms, err := offer.BillingTerms()
		if err != nil {
			return out, err
		}
		// Selection shows the catalog amount before any eligible personal discount.
		termsSnapshot := terms.Snapshot()
		termsSnapshot.PSPMinimumMinor = 0
		terms, err = billing.TermsFromServer(termsSnapshot)
		if err != nil {
			return out, err
		}
		cost, err := billing.Amount(terms, v.BaseMinor, devices-int64(offer.IncludedDevices()), v.DurationDays*86400)
		if err != nil {
			return out, err
		}
		out.Offers = append(out.Offers, PurchaseOffer{ID: v.OfferID, Name: name, Description: description, DurationDays: v.DurationDays,
			IncludedDevices: offer.IncludedDevices(), BaseMinor: v.BaseMinor, Devices: devices, AmountMinor: cost.AmountMinor})
	}
	rows, err := d.db.QueryContext(ctx, `SELECT id,bytes,price_minor FROM bypass_packages
	 WHERE sale_state='available'
	 AND EXISTS(SELECT 1 FROM bypass_admin_config WHERE singleton AND enabled)
	 ORDER BY bytes,id LIMIT 100`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var item PurchasePackage
		if err = rows.Scan(&item.ID, &item.Bytes, &item.PriceMinor); err != nil {
			rows.Close()
			return out, err
		}
		out.Packages = append(out.Packages, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if limitsKnown {
		for i, item := range out.Packages {
			quote, err := d.BypassQuote(ctx, item.ID)
			if err != nil {
				return out, err
			}
			v := quote.Snapshot().Bypass
			out.Packages[i].Bytes, out.Packages[i].PriceMinor = v.Bytes, v.PriceMinor
		}
	}
	if d.promos != nil {
		rows, err := d.db.QueryContext(ctx, `SELECT ref,reward FROM promo_grants WHERE user_id=$1 AND kind='discount' AND state='available' AND (valid_until IS NULL OR valid_until>$2) ORDER BY ref LIMIT 100`, owner, d.now())
		if err != nil {
			return out, err
		}
		defer rows.Close()
		for rows.Next() {
			var v PurchaseDiscount
			if err = rows.Scan(&v.Ref, &v.Percent); err != nil {
				return out, err
			}
			out.Discounts = append(out.Discounts, v)
		}
		if err = rows.Err(); err != nil {
			return out, err
		}
	}
	return out, nil
}

// Preview calculates an interactive estimate without creating an order draft.
// Payment limits, provider readiness and sales availability remain mandatory in
// Select/Open, which are the only paths that can create a payable order.
func (s *PurchaseQuotes) Preview(ctx context.Context, owner string, selection orderdto.Request, grantRef string) (PurchasePreview, error) {
	if actor.FromContext(ctx).Authorize(actor.Self, owner) != nil {
		return PurchasePreview{}, actor.ErrForbidden
	}
	if err := s.reads.drafts.checkConsent(ctx, owner); err != nil {
		return PurchasePreview{}, err
	}
	raw, err := json.Marshal(selection)
	if err != nil {
		return PurchasePreview{}, err
	}
	selection, err = orderdto.DecodeRequest(raw, orderdto.Context{Owner: owner})
	if err != nil || selection.Currency != "RUB" {
		return PurchasePreview{}, orderdraft.ErrInvalid
	}
	conditions, err := s.reads.Conditions(ctx, owner)
	if err != nil {
		return PurchasePreview{}, err
	}
	if conditions.AccountState != "enabled" || selection.Revision != conditions.Revision {
		return PurchasePreview{}, orderdraft.ErrAccountChanged
	}
	maximum := catalog.MaximumDevices
	limits := s.reads.drafts.policy.Limits
	if limits.DeviceMaximumKnown && limits.DeviceMaximum < maximum {
		maximum = limits.DeviceMaximum
	}
	var amount billing.Calculation
	var extraDevicesAmount int64
	var currency string
	var discountPercent int64
	switch selection.Kind {
	case "ordinary_period":
		reader, err := NewCatalogReader(ctx, s.reads.drafts.db)
		if err != nil {
			return PurchasePreview{}, err
		}
		offer, err := reader.Select(ctx, selection.ProductRef)
		if err != nil {
			return PurchasePreview{}, err
		}
		if selection.Quantity < int64(offer.IncludedDevices()) || selection.Quantity > maximum {
			return PurchasePreview{}, orderdraft.ErrInvalid
		}
		terms, err := offer.BillingTerms()
		if err != nil {
			return PurchasePreview{}, err
		}
		// Stored tariff PSP minimum is evaluated only when creating a payable quote.
		serverTerms := terms.Snapshot()
		serverTerms.PSPMinimumMinor = 0
		terms, err = billing.TermsFromServer(serverTerms)
		if err != nil {
			return PurchasePreview{}, err
		}
		v := offer.Snapshot()
		extraDevices := selection.Quantity - int64(offer.IncludedDevices())
		if grantRef == "" {
			grantRef, discountPercent, err = s.automaticDiscount(ctx, owner, selection.ProductRef)
		} else {
			discountPercent, err = s.previewDiscount(ctx, owner, grantRef, selection.ProductRef)
		}
		if err != nil {
			return PurchasePreview{}, err
		}
		if discountPercent > 0 {
			amount, err = billing.AmountDiscounted(terms, v.BaseMinor, extraDevices, v.DurationDays*86400, discountPercent)
			if err != nil {
				return PurchasePreview{}, err
			}
		} else {
			amount, err = billing.Amount(terms, v.BaseMinor, extraDevices, v.DurationDays*86400)
			if err != nil {
				return PurchasePreview{}, err
			}
		}
		if extraDevices > 0 {
			var extra billing.Calculation
			if discountPercent > 0 {
				extra, err = billing.AmountDiscounted(terms, 0, extraDevices, v.DurationDays*86400, discountPercent)
			} else {
				extra, err = billing.Amount(terms, 0, extraDevices, v.DurationDays*86400)
			}
			if err != nil {
				return PurchasePreview{}, err
			}
			extraDevicesAmount = extra.AmountMinor
			if extraDevicesAmount > amount.AmountMinor {
				extraDevicesAmount = amount.AmountMinor
			}
		}
		currency = v.Currency
	case "device_extension":
		if grantRef != "" {
			return PurchasePreview{}, orderdraft.ErrInvalid
		}
		current, err := s.reads.a.ReadTerms(ctx, owner)
		if err != nil {
			return PurchasePreview{}, err
		}
		period := current.Current
		if period == nil || period.ID != selection.ProductRef || period.Period.Source.Kind != "paid" || period.Quote == nil || selection.Quantity < 1 || current.Devices > maximum-selection.Quantity {
			return PurchasePreview{}, orderdraft.ErrInvalid
		}
		saved := period.Quote.Snapshot()
		offer, err := catalog.RestoreOwned(saved.Terms, saved.TermsHash)
		if err != nil {
			return PurchasePreview{}, err
		}
		terms, err := offer.BillingTerms()
		if err != nil {
			return PurchasePreview{}, err
		}
		serverTerms := terms.Snapshot()
		serverTerms.PSPMinimumMinor = 0
		terms, err = billing.TermsFromServer(serverTerms)
		if err != nil {
			return PurchasePreview{}, err
		}
		remaining := period.Period.End.Sub(s.reads.drafts.now())
		amount, err = billing.AmountForDuration(terms, 0, selection.Quantity, remaining)
		if err != nil {
			return PurchasePreview{}, err
		}
		currency = saved.Currency
		extraDevicesAmount = amount.AmountMinor
	default:
		return PurchasePreview{}, orderdraft.ErrInvalid
	}
	if amount.AmountMinor <= 0 || amount.AmountMinor > orderdto.MaxSafeMinor {
		return PurchasePreview{}, orderdraft.ErrInvalid
	}
	baseAmount := amount.AmountMinor - extraDevicesAmount
	return PurchasePreview{SchemaVersion: 1, OwnerRef: owner, Kind: selection.Kind, ProductRef: selection.ProductRef, Quantity: selection.Quantity, AmountMinor: amount.AmountMinor, BaseAmountMinor: baseAmount, ExtraDevicesAmountMinor: extraDevicesAmount, Currency: currency, Revision: conditions.Revision, DiscountPercent: discountPercent, DiscountGrantRef: grantRef}, nil
}

func (s *PurchaseQuotes) automaticDiscount(ctx context.Context, owner, offerID string) (string, int64, error) {
	if s.reads.drafts.promos == nil {
		return "", 0, nil
	}
	rows, err := s.reads.drafts.db.QueryContext(ctx, `SELECT g.ref FROM promo_grants g WHERE g.user_id=$1 AND g.kind='discount' AND g.state='available' AND (g.valid_until IS NULL OR g.valid_until>$2) AND NOT EXISTS(SELECT 1 FROM promo_reservations r WHERE r.grant_ref=g.ref AND r.state='reserved') ORDER BY g.reward DESC,g.ref LIMIT 100`, owner, s.reads.drafts.now())
	if err != nil {
		return "", 0, err
	}
	refs := make([]string, 0, 8)
	for rows.Next() {
		var ref string
		if err = rows.Scan(&ref); err != nil {
			rows.Close()
			return "", 0, err
		}
		refs = append(refs, ref)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return "", 0, err
	}
	if err = rows.Close(); err != nil {
		return "", 0, err
	}
	var bestRef string
	var bestPercent int64
	for _, ref := range refs {
		percent, err := s.previewDiscount(ctx, owner, ref, offerID)
		if err != nil {
			return "", 0, err
		}
		if percent > bestPercent {
			bestRef, bestPercent = ref, percent
		}
	}
	return bestRef, bestPercent, nil
}

func (s *PurchaseQuotes) previewDiscount(ctx context.Context, owner, ref, offerID string) (int64, error) {
	var percent int64
	var raw []byte
	var until sql.NullTime
	err := s.reads.drafts.db.QueryRowContext(ctx, `SELECT reward,terms,valid_until FROM promo_grants WHERE ref=$1 AND user_id=$2 AND kind='discount' AND state='available'`, ref, owner).Scan(&percent, &raw, &until)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrPromoGrant
	}
	if err != nil {
		return 0, err
	}
	if until.Valid && !s.reads.drafts.now().Before(until.Time) {
		return 0, ErrPromoGrant
	}
	var scope promoTerms
	if strictCatalogJSON(raw, &scope) != nil || percent < 1 || percent > 100 {
		return 0, ErrPromoGrant
	}
	if len(scope.TariffIDs) == 0 {
		return percent, nil
	}
	for _, id := range scope.TariffIDs {
		if id == offerID {
			return percent, nil
		}
	}
	return 0, ErrPromoGrant
}
