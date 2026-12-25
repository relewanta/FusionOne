package web

import (
	"errors"
	"net/http"
	"remnawave-fusion/internal/auth"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/billing"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"strconv"
)

// Explicit candidate composition; unbound routes fail closed, never query a
// legacy transaction ID or infer ownership from a request body.
func (h *Handler) SetR1Orders(s *v1candidate.OrderReads) { h.r1Orders = s }
func respondOrderError(w http.ResponseWriter, status int, code string) {
	httputil.RespondJSON(w, status, orderdto.Error{ErrorCode: code, Code: code, Revision: 0, Message: "Не удалось выполнить действие с заказом"})
}
func orderReadError(w http.ResponseWriter, err error) {
	status, code := 503, "order_read_unavailable"
	if errors.Is(err, auth.ErrRestoreSession) {
		status, code = 401, "session_unavailable"
	} else if errors.Is(err, v1candidate.ErrConsentRequired) {
		status, code = 403, "agreements_required"
	} else if errors.Is(err, orderdraft.ErrUnavailable) {
		status, code = 404, "order_not_found"
	} else if errors.Is(err, actor.ErrForbidden) {
		status, code = 403, "order_forbidden"
	} else if errors.Is(err, v1candidate.ErrPromoGrant) || errors.Is(err, v1candidate.ErrPromoReserved) {
		status, code = 409, "discount_unavailable"
	} else if errors.Is(err, billing.Code("device_cap_exceeded")) {
		status, code = 400, "device_cap_exceeded"
	} else if errors.Is(err, billing.Code("below_psp_minimum")) {
		status, code = 400, "below_psp_minimum"
	} else if errors.Is(err, orderdraft.ErrInvalid) {
		status, code = 400, "order_read_invalid"
	} else {
		var wire orderdto.Code
		if errors.As(err, &wire) {
			switch wire {
			case "owner_mismatch":
				status, code = 403, string(wire)
			case "invalid_payload", "unsupported_version", "currency_unsupported", "revision_invalid", "selection_invalid", "amount_out_of_range":
				status, code = 400, string(wire)
			}
		}
	}
	respondOrderError(w, status, code)
}
func (h *Handler) HandleR1Order(w http.ResponseWriter, r *http.Request) {
	h.r1OrderRead(w, r, false, false)
}
func (h *Handler) HandleR1Orders(w http.ResponseWriter, r *http.Request) {
	h.r1OrderRead(w, r, true, false)
}
func (h *Handler) HandleR1CurrentSubscriptionOrder(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		respondOrderError(w, 401, "session_unavailable")
		return
	}
	if h.r1Orders == nil {
		orderReadError(w, errors.New("r1_not_bound"))
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	view, err := h.r1Orders.CurrentSubscription(ctx, owner.String())
	if err != nil {
		orderReadError(w, err)
		return
	}
	httputil.RespondJSON(w, http.StatusOK, view)
}

func (h *Handler) HandleR1Conditions(w http.ResponseWriter, r *http.Request) {
	h.r1OrderRead(w, r, false, true)
}
func (h *Handler) r1OrderRead(w http.ResponseWriter, r *http.Request, history, conditions bool) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		respondOrderError(w, 401, "session_unavailable")
		return
	}
	if h.r1Orders == nil {
		orderReadError(w, errors.New("r1_not_bound"))
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	if conditions {
		v, e := h.r1Orders.Conditions(ctx, owner.String())
		if e != nil {
			orderReadError(w, e)
			return
		}
		httputil.RespondJSON(w, 200, v)
		return
	}
	if history {
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			limit, err = strconv.Atoi(raw)
			if err != nil {
				orderReadError(w, orderdraft.ErrInvalid)
				return
			}
		}
		v, e := h.r1Orders.History(ctx, owner.String(), limit, r.URL.Query().Get("before"))
		if e != nil {
			orderReadError(w, e)
			return
		}
		httputil.RespondJSON(w, 200, v)
		return
	}
	v, err := h.r1Orders.Read(ctx, owner.String(), r.PathValue("id"))
	if err != nil {
		orderReadError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, v)
}
