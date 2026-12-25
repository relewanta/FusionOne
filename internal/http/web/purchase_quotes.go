package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"remnawave-fusion/internal/auth"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/payment"
	"strconv"
	"time"
)

func (h *Handler) SetR1PurchaseQuotes(s *v1candidate.PurchaseQuotes) { h.r1Quotes = s }
func (h *Handler) SetR1Sales(s *v1candidate.SalesStore)              { h.r1Sales = s }
func (h *Handler) SetR1PaymentCheck(check func(context.Context, string, string) error) {
	h.r1PaymentCheck = check
}

func (h *Handler) PurchaseAvailable(ctx context.Context) (bool, error) {
	if h == nil || h.r1Sales == nil || h.r1Quotes == nil || !h.r1Quotes.PaymentsBound() {
		return false, nil
	}
	return h.r1Sales.CanOpen(ctx, "ordinary_period")
}

func (h *Handler) HandleR1Quote(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		respondOrderError(w, 401, "session_unavailable")
		return
	}
	if h.r1Quotes == nil {
		orderReadError(w, errors.New("r1_not_bound"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		orderReadError(w, orderdraft.ErrInvalid)
		return
	}
	selection, err := orderdto.DecodeRequest(raw, orderdto.Context{Owner: owner.String()})
	if err != nil {
		orderReadError(w, err)
		return
	}
	channel := r.Header.Get("X-Fusion-Channel")
	if channel == "" {
		channel = "web"
	}
	// Channel is attribution only; both shells have identical authenticated rights.
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	grant := r.Header.Get("X-Fusion-Discount-Grant")
	var quote orderdto.ReadView
	if key := r.Header.Get("Idempotency-Key"); key != "" {
		method, methodErr := strconv.Atoi(r.Header.Get("X-Fusion-Payment-Method"))
		amount, amountErr := strconv.ParseInt(r.Header.Get("X-Fusion-Amount-Minor"), 10, 64)
		if methodErr != nil || amountErr != nil {
			orderReadError(w, orderdraft.ErrInvalid)
			return
		}
		quote, err = h.r1Quotes.SelectSubscription(ctx, owner.String(), channel, selection, grant, v1candidate.PurchaseIntent{Key: key, Method: method, Amount: amount})
	} else {
		quote, err = h.r1Quotes.Select(ctx, owner.String(), channel, selection, grant)
	}
	if err != nil {
		if errors.Is(err, orderdraft.ErrAccountChanged) || errors.Is(err, orderdraft.ErrSelectionChanged) {
			respondOrderError(w, 409, "selection_changed")
			return
		}
		orderReadError(w, err)
		return
	}
	httputil.RespondJSON(w, 201, quote)
}

func (h *Handler) HandleR1Preview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		respondOrderError(w, 401, "session_unavailable")
		return
	}
	if h.r1Quotes == nil {
		orderReadError(w, errors.New("r1_not_bound"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		orderReadError(w, orderdraft.ErrInvalid)
		return
	}
	selection, err := orderdto.DecodeRequest(raw, orderdto.Context{Owner: owner.String()})
	if err != nil {
		orderReadError(w, err)
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	preview, err := h.r1Quotes.Preview(ctx, owner.String(), selection, r.Header.Get("X-Fusion-Discount-Grant"))
	if err != nil {
		orderReadError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, preview)
}

func (h *Handler) HandleR1PurchaseOptions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		respondOrderError(w, 401, "session_unavailable")
		return
	}
	if h.r1Quotes == nil {
		orderReadError(w, errors.New("r1_not_bound"))
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	options, err := h.r1Quotes.Options(ctx, owner.String())
	if err != nil {
		orderReadError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, options)
}

func (h *Handler) HandleR1Bypass(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		respondOrderError(w, 401, "session_unavailable")
		return
	}
	if h.r1Quotes == nil {
		orderReadError(w, errors.New("r1_not_bound"))
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	options, err := h.r1Quotes.Options(ctx, owner.String())
	if err != nil {
		orderReadError(w, err)
		return
	}
	balance, err := h.r1Quotes.BypassBalance(ctx, owner.String())
	if err != nil {
		orderReadError(w, err)
		return
	}
	packages := make([]map[string]any, 0, len(options.Packages))
	for _, item := range options.Packages {
		whole, fraction := item.PriceMinor/100, item.PriceMinor%100
		packages = append(packages, map[string]any{
			"id": item.ID, "traffic_bytes": item.Bytes,
			"name":  fmt.Sprintf("%d ГБ", item.Bytes/1_000_000_000),
			"price": fmt.Sprintf("%d.%02d", whole, fraction),
		})
	}
	httputil.RespondJSON(w, 200, map[string]any{
		"enabled":         options.PaymentsAvailable && len(packages) > 0,
		"packages":        packages,
		"purchased_bytes": balance.PurchasedBytes,
		"used_bytes":      balance.UsedBytes,
		"remaining_bytes": balance.RemainingBytes,
	})
}

func (h *Handler) HandleR1OrderPay(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		respondOrderError(w, 401, "session_unavailable")
		return
	}
	if h.r1Quotes == nil {
		orderReadError(w, errors.New("r1_not_bound"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1))
	if err != nil || len(body) != 0 {
		orderReadError(w, orderdraft.ErrInvalid)
		return
	}
	// The authenticated final confirmation survives a dropped browser connection.
	// Checkout still fences the attempt before sending anything to the provider.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 40*time.Second)
	defer cancel()
	ctx = actor.WithContext(ctx, actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	view, err := h.r1Quotes.Open(ctx, owner.String(), r.PathValue("id"), r.Header.Get("If-Match"))
	if err != nil {
		if errors.Is(err, auth.ErrRestoreSession) {
			respondOrderError(w, 401, "session_unavailable")
			return
		}
		if errors.Is(err, v1candidate.ErrConsentRequired) {
			respondOrderError(w, 403, "agreements_required")
			return
		}
		status, code := orderPayError(err)
		respondOrderError(w, status, code)
		return
	}
	httputil.RespondJSON(w, 200, view)
}

func (h *Handler) HandleR1OrderCheckPayment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		respondOrderError(w, 401, "session_unavailable")
		return
	}
	if h.r1PaymentCheck == nil || h.r1Orders == nil {
		respondOrderError(w, 503, "payment_check_unavailable")
		return
	}
	if h.state != nil && !h.state.IncrementRateLimitContext(r.Context(), "payment-check:"+owner.String(), 10, time.Minute) {
		respondOrderError(w, 429, "payment_check_rate_limited")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	ctx = actor.WithContext(ctx, actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	if err = h.r1PaymentCheck(ctx, owner.String(), r.PathValue("id")); err != nil {
		respondOrderError(w, 503, "payment_check_unavailable")
		return
	}
	view, err := h.r1Orders.Read(ctx, owner.String(), r.PathValue("id"))
	if err != nil {
		orderReadError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, view)
}

func orderPayError(err error) (int, string) {
	switch {
	case errors.Is(err, payment.ErrCustomerEmailRequired):
		return 409, "verified_email_required"
	case errors.Is(err, v1candidate.ErrPromoGrant), errors.Is(err, v1candidate.ErrPromoReserved):
		return 409, "discount_unavailable"
	case errors.Is(err, v1candidate.ErrProviderRejected):
		return 409, "provider_rejected"
	case errors.Is(err, v1candidate.ErrCheckoutNotSent):
		return 409, "payment_not_sent"
	case errors.Is(err, v1candidate.ErrCheckoutInProgress):
		return 409, "checkout_in_progress"
	case errors.Is(err, v1candidate.ErrActivePurchase):
		return 409, "active_purchase_requires_resolution"
	case errors.Is(err, orderdraft.ErrSelectionChanged), errors.Is(err, orderdraft.ErrAccountChanged), errors.Is(err, orderdraft.ErrExpired):
		return 409, "selection_changed"
	default:
		return 503, "payment_unavailable"
	}
}

// Once canonical checkout is bound, legacy mutable invoice producers cannot
// bypass immutable drafts, the attempt journal or the current account fence.
func (h *Handler) rejectLegacyPurchase(w http.ResponseWriter) bool {
	if h.r1Quotes == nil {
		return false
	}
	w.Header().Set("Cache-Control", "no-store, private")
	respondOrderError(w, 409, "canonical_order_required")
	return true
}
