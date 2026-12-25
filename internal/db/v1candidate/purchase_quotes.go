package v1candidate

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

// Shared server quote boundary for Web/Mini. Selection carries no client price,
// rounding, merchant or entitlement authority. Creating a draft never opens PSP.
type PurchaseQuotes struct {
	reads    *OrderReads
	checkout *Checkout
}

func NewPurchaseQuotes(reads *OrderReads) (*PurchaseQuotes, error) {
	if reads == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &PurchaseQuotes{reads: reads}, nil
}

// PurchaseIntent is supplied only by the explicit confirmation flow.
type PurchaseIntent struct {
	Key    string
	Method int
	Amount int64
}

func (s *PurchaseQuotes) SelectSubscription(ctx context.Context, owner, channel string, selection orderdto.Request, grantRef string, intent PurchaseIntent) (orderdto.ReadView, error) {
	key, err := uuid.Parse(intent.Key)
	if err != nil || key.Version() != 4 || selection.Kind != "ordinary_period" || intent.Method <= 0 || intent.Amount <= 0 || intent.Amount > orderdto.MaxSafeMinor {
		return orderdto.ReadView{}, orderdraft.ErrInvalid
	}
	intent.Key = key.String()
	return s.selectOrder(ctx, owner, channel, selection, grantRef, intent)
}

// Grant ref is optional selection of an existing owner-bound server promo grant;
// PromoStore verifies eligibility and reserves it in the draft transaction.
func (s *PurchaseQuotes) Select(ctx context.Context, owner, channel string, selection orderdto.Request, grantRef string) (orderdto.ReadView, error) {
	return s.selectOrder(ctx, owner, channel, selection, grantRef, PurchaseIntent{})
}

func (s *PurchaseQuotes) selectOrder(ctx context.Context, owner, channel string, selection orderdto.Request, grantRef string, intent PurchaseIntent) (orderdto.ReadView, error) {
	if actor.FromContext(ctx).Authorize(actor.Self, owner) != nil {
		return orderdto.ReadView{}, actor.ErrForbidden
	}
	if err := s.reads.drafts.checkConsent(ctx, owner); err != nil {
		return orderdto.ReadView{}, err
	}
	if channel != "web" && channel != "miniapp" {
		return orderdto.ReadView{}, orderdraft.ErrInvalid
	}
	raw, err := json.Marshal(selection)
	if err != nil {
		return orderdto.ReadView{}, err
	}
	selection, err = orderdto.DecodeRequest(raw, orderdto.Context{Owner: owner})
	if err != nil {
		return orderdto.ReadView{}, err
	}
	if intent.Key == "" && grantRef == "" && selection.Kind == "ordinary_period" {
		grantRef, _, err = s.automaticDiscount(ctx, owner, selection.ProductRef)
		if err != nil {
			return orderdto.ReadView{}, err
		}
	}
	if grantRef != "" && (!validCatalogID(grantRef) || selection.Kind != "ordinary_period") {
		return orderdto.ReadView{}, orderdraft.ErrInvalid
	}
	d := s.reads.drafts
	id := uuid.NewString()
	if intent.Key != "" {
		id = uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:subscription-checkout:"+owner+":"+intent.Key)).String()
		old, err := d.Read(ctx, id, owner)
		if err == nil {
			q := old.Quote.Snapshot()
			if old.PaymentMethod != intent.Method || old.Channel != channel || old.AccountRevision != selection.Revision ||
				q.Kind != selection.Kind || q.Currency != selection.Currency || q.AmountMinor != intent.Amount ||
				q.Terms.OfferID != selection.ProductRef || q.Devices != selection.Quantity || discountGrantRef(q.Discount) != grantRef {
				return orderdto.ReadView{}, orderdraft.ErrSelectionChanged
			}
			return s.reads.Read(ctx, owner, id)
		}
		if !errors.Is(err, orderdraft.ErrUnavailable) {
			return orderdto.ReadView{}, err
		}
		if s.checkout == nil || !s.checkout.hasPaymentMethod(intent.Method) {
			return orderdto.ReadView{}, orderdraft.ErrUnavailable
		}
	}
	var draft Draft
	switch selection.Kind {
	case "ordinary_period":
		reader, err := NewCatalogReader(ctx, d.db)
		if err != nil {
			return orderdto.ReadView{}, err
		}
		terms, err := reader.Select(ctx, selection.ProductRef)
		if err != nil {
			return orderdto.ReadView{}, err
		}
		if intent.Key != "" {
			conditions, err := s.reads.Conditions(ctx, owner)
			if err != nil {
				return orderdto.ReadView{}, err
			}
			if selection.Revision != conditions.Revision || selection.Quantity != subscriptionDevices(conditions, int64(terms.IncludedDevices())) {
				return orderdto.ReadView{}, orderdraft.ErrSelectionChanged
			}
		}
		draft, err = d.CreateOrdinary(ctx, DraftCommand{ID: id, OwnerID: owner, OfferID: selection.ProductRef, SelectedTermsHash: terms.Hash(), Channel: channel, Devices: selection.Quantity, GrantRef: grantRef, ExpectedAccountRevision: selection.Revision, PaymentMethod: intent.Method, ExpectedAmount: intent.Amount})
		if err != nil {
			return orderdto.ReadView{}, err
		}
	case "bypass_pack":
		if selection.Quantity != 1 {
			return orderdto.ReadView{}, orderdraft.ErrInvalid
		}
		quote, err := d.BypassQuote(ctx, selection.ProductRef)
		if err != nil {
			return orderdto.ReadView{}, err
		}
		draft, err = d.CreateBypass(ctx, BypassDraftCommand{ID: id, OwnerID: owner, PackageID: selection.ProductRef, SelectionHash: quote.Hash(), Channel: channel, ExpectedAccountRevision: selection.Revision})
		if err != nil {
			return orderdto.ReadView{}, err
		}
	case "device_extension":
		terms, err := s.reads.a.ReadTerms(ctx, owner)
		if err != nil {
			return orderdto.ReadView{}, err
		}
		if terms.Current == nil || terms.Current.ID != selection.ProductRef {
			return orderdto.ReadView{}, orderdraft.ErrUnavailable
		}
		current := terms.Current
		draft, err = d.CreateAddon(ctx, AddonDraftCommand{ID: id, OwnerID: owner, PeriodID: current.ID, Channel: channel, Quantity: selection.Quantity, ExpectedPeriodRevision: current.PeriodRevision, ExpectedAnchorVersion: current.AnchorVersion, ExpectedBaseLimit: terms.Devices, ExpectedAccountRevision: selection.Revision})
		if err != nil {
			return orderdto.ReadView{}, err
		}
	default:
		return orderdto.ReadView{}, orderdraft.ErrInvalid
	}
	return s.reads.Read(ctx, owner, draft.ID)
}
