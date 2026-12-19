package r1profile

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
)

// paymentView is the compatibility DTO used by the account UI. It is derived
// solely from the caller-owned immutable R1 order/attempt view; it never queries
// or exposes a legacy payment row or provider response.
func paymentView(v orderdto.ReadView) map[string]any {
	status := v.Status
	switch status {
	case "access_pending", "paid":
		status = "provisioning"
	case "purchased_scheduled", "fulfilled":
		status = "fulfilled"
	case "creating", "unknown", "resolution_required":
		status = "pending"
	}
	target := "subscription"
	switch v.Kind {
	case "device_extension":
		target = "buy_device"
	case "bypass_pack":
		target = "bypass:" + v.Purchased.OfferID
	}
	major, minor := v.AmountMinor/100, v.AmountMinor%100
	return map[string]any{
		"id": v.ID, "status": status,
		"amount": fmt.Sprintf("%d.%02d", major, minor),
		"target": target, "created_at": v.CreatedAt,
		"pay_url": v.PaymentURL, "kind": v.Kind,
	}
}

func (s *CanonicalIngress) paymentHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	claims := middleware.GetUserClaims(r.Context())
	if claims == nil || s.orders == nil {
		unauthorized(w)
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: claims.UserID.String()})
	rows, err := s.orders.History(ctx, claims.UserID.String(), 50, "")
	if err != nil {
		unavailable(w)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, paymentView(row))
	}
	httputil.RespondJSON(w, http.StatusOK, out)
}

func (s *CanonicalIngress) paymentStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	claims := middleware.GetUserClaims(r.Context())
	id := strings.TrimSpace(r.PathValue("id"))
	if claims == nil || s.orders == nil {
		unauthorized(w)
		return
	}
	if _, err := uuid.Parse(id); err != nil {
		http.NotFound(w, r)
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: claims.UserID.String()})
	view, err := s.orders.Read(ctx, claims.UserID.String(), id)
	if err != nil {
		// R1 intentionally returns the same result for a missing and another
		// account's order, so this endpoint cannot be used to enumerate orders.
		if errors.Is(err, orderdraft.ErrUnavailable) {
			http.NotFound(w, r)
		} else {
			unavailable(w)
		}
		return
	}
	httputil.RespondJSON(w, http.StatusOK, paymentView(view))
}
