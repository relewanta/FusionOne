package v1candidate

import (
	"context"
	"encoding/json"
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

// Grant ref is optional selection of an existing owner-bound server promo grant;
// PromoStore verifies eligibility and reserves it in the draft transaction.
func (s *PurchaseQuotes) Select(ctx context.Context, owner, channel string, selection orderdto.Request, grantRef string) (orderdto.ReadView, error) {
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
	if grantRef == "" && selection.Kind == "ordinary_period" {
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
		draft, err = d.CreateOrdinary(ctx, DraftCommand{ID: id, OwnerID: owner, OfferID: selection.ProductRef, SelectedTermsHash: terms.Hash(), Channel: channel, Devices: selection.Quantity, GrantRef: grantRef, ExpectedAccountRevision: selection.Revision})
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
