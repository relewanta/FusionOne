package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/recovery"
	"strconv"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/httputil"
)

type OwnerOperationsCommander interface {
	Execute(context.Context, v1candidate.OwnerOperationCommand) (v1candidate.OwnerOperationResult, error)
}

type OwnerOperationsReader interface {
	Read(context.Context, string, int) (v1candidate.OperationsView, error)
}

func (h *Handler) WithR1Operations(port OwnerOperationsReader) (*Handler, error) {
	if h == nil || port == nil {
		return nil, errors.New("canonical_owner_operations_required")
	}
	copy := *h
	copy.r1Operations = port
	return &copy, nil
}
func (h *Handler) handleR1Operations(w http.ResponseWriter, r *http.Request) {
	if actor.FromContext(r.Context()).Authorize(actor.Owner, "") != nil {
		httputil.RespondError(w, 403, "owner_required")
		return
	}
	if h.r1Operations == nil {
		httputil.RespondError(w, 503, "canonical_operations_unavailable")
		return
	}
	if r.Method == "POST" {
		port, ok := h.r1Operations.(OwnerOperationsCommander)
		if !ok {
			httputil.RespondError(w, 503, "canonical_operation_commands_unavailable")
			return
		}
		var command v1candidate.OwnerOperationCommand
		raw, decodeErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if decodeErr != nil || recovery.ValidateJSONStructure(raw) != nil {
			httputil.RespondError(w, 400, "invalid_operation_command")
			return
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&command) != nil {
			httputil.RespondError(w, 400, "invalid_operation_command")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		result, err := port.Execute(ctx, command)
		if err != nil {
			status := 409
			code := "operation_unresolved"
			if errors.Is(err, actor.ErrForbidden) {
				status = 403
				code = "owner_required"
			}
			if errors.Is(err, orderdraft.ErrInvalid) {
				status = 400
				code = "invalid_operation_command"
			}
			if errors.Is(err, v1candidate.ErrOperationUnavailable) {
				status = 503
				code = "operation_capability_unavailable"
			}
			if errors.Is(err, v1candidate.ErrSalesConfiguration) {
				status = 409
				code = "sales_configuration_unavailable"
			}
			if errors.Is(err, v1candidate.ErrSalesMerchant) {
				status = 409
				code = "sales_merchant_unverified"
			}
			if errors.Is(err, v1candidate.ErrInboundUnsafe) {
				status = 409
				code = "inbound_separation_unverified"
			}
			// T-092 never sends PATCH. Keep a failed read distinct from a stable
			// Panel response that conflicts with the expected state.
			if errors.Is(err, v1candidate.ErrVPNPanelObservationUnavailable) {
				status = 503
				code = "panel_observation_unavailable"
			}
			if errors.Is(err, v1candidate.ErrVPNStateConflict) {
				status = 409
				code = "panel_state_conflict"
			}
			httputil.RespondError(w, status, code)
			return
		}
		httputil.RespondJSON(w, 200, result)
		return
	}
	if r.Method != "GET" {
		httputil.RespondError(w, 405, "method_not_allowed")
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > 100 {
			httputil.RespondError(w, 400, "invalid_operation_limit")
			return
		}
		limit = n
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	view, err := h.r1Operations.Read(ctx, r.URL.Query().Get("user_id"), limit)
	if err != nil {
		if errors.Is(err, actor.ErrForbidden) {
			httputil.RespondError(w, 403, "owner_required")
		} else {
			httputil.RespondError(w, 503, "canonical_operations_unavailable")
		}
		return
	}
	httputil.RespondJSON(w, 200, view)
}
