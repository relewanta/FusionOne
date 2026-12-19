package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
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
	SchemaVersion     int                 `json:"schema_version"`
	OwnerRef          string              `json:"owner_ref"`
	Conditions        orderdto.Conditions `json:"conditions"`
	MaximumDevices    int64               `json:"maximum_devices"`
	PaymentsAvailable bool                `json:"payments_available"`
	Offers            []PurchaseOffer     `json:"offers"`
	Packages          []PurchasePackage   `json:"packages"`
	Discounts         []PurchaseDiscount  `json:"discounts"`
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

func (s *PurchaseQuotes) Options(ctx context.Context, owner string) (PurchaseOptions, error) {
	conditions, err := s.reads.Conditions(ctx, owner)
	if err != nil {
		return PurchaseOptions{}, err
	}
	d := s.reads.drafts
	out := PurchaseOptions{SchemaVersion: 1, OwnerRef: owner, Conditions: conditions, MaximumDevices: d.policy.Limits.DeviceMaximum, PaymentsAvailable: s.PaymentsBound(), Offers: []PurchaseOffer{}, Packages: []PurchasePackage{}, Discounts: []PurchaseDiscount{}}
	limitsKnown := d.policy.Limits.DeviceMaximumKnown && d.policy.Limits.PSPMaximumKnown
	out.PaymentsAvailable = out.PaymentsAvailable && limitsKnown
	if out.PaymentsAvailable {
		// Advisory UI state only; create admission still rechecks under its PG fence.
		err = d.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sales_policy WHERE scope='all' AND mode='open') AND EXISTS(SELECT 1 FROM security_recovery_state WHERE singleton AND NOT recovery_hold)`).Scan(&out.PaymentsAvailable)
		if err != nil {
			return out, err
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
		out.Offers = append(out.Offers, PurchaseOffer{ID: v.OfferID, Name: name, Description: description, DurationDays: v.DurationDays, IncludedDevices: offer.IncludedDevices(), BaseMinor: v.BaseMinor})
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
