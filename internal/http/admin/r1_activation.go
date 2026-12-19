package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/httputil"
)

type ownerActivationReader interface {
	Activation(context.Context, time.Time, time.Time) (v1candidate.ActivationSummary, error)
}

func (h *Handler) handleR1Activation(w http.ResponseWriter, r *http.Request, query url.Values) {
	if actor.FromContext(r.Context()).Authorize(actor.Owner, "") != nil {
		httputil.RespondError(w, 403, "owner_required")
		return
	}
	if r.Method != http.MethodGet {
		httputil.RespondError(w, 405, "method_not_allowed")
		return
	}
	if len(query) != 3 || len(query["view"]) != 1 || query.Get("view") != "activation" || len(query["from"]) != 1 || len(query["to"]) != 1 {
		httputil.RespondError(w, 400, "invalid_activation_window")
		return
	}
	from, fromErr := time.Parse(time.RFC3339Nano, query.Get("from"))
	to, toErr := time.Parse(time.RFC3339Nano, query.Get("to"))
	if fromErr != nil || toErr != nil {
		httputil.RespondError(w, 400, "invalid_activation_window")
		return
	}
	port, ok := h.r1Operations.(ownerActivationReader)
	if !ok {
		httputil.RespondError(w, 503, "canonical_activation_unavailable")
		return
	}
	view, err := port.Activation(r.Context(), from, to)
	if err != nil {
		status, code := 503, "canonical_activation_unavailable"
		if errors.Is(err, actor.ErrForbidden) {
			status, code = 403, "owner_required"
		}
		if errors.Is(err, orderdraft.ErrInvalid) {
			status, code = 400, "invalid_activation_window"
		}
		httputil.RespondError(w, status, code)
		return
	}
	httputil.RespondJSON(w, 200, view)
}
