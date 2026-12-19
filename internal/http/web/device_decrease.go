package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/recovery"
)

// SetR1Periods is an explicit server composition binding after candidate baseline
// verification. Missing binding never falls back to legacy entitlement setters.
func (h *Handler) SetR1Periods(a *v1candidate.PeriodAllocator) { h.r1Periods = a }
func decreaseError(w http.ResponseWriter, err error) {
	status, code := 503, "device_selection_unavailable"
	if errors.Is(err, v1candidate.ErrConsentRequired) || errors.Is(err, v1candidate.ErrLegalRevision) {
		status, code = 403, "current_legal_consent_required"
	} else if errors.Is(err, orderdraft.ErrInvalid) {
		status, code = 400, "device_selection_invalid"
	} else if errors.Is(err, orderdraft.ErrSelectionChanged) || errors.Is(err, v1candidate.ErrDeviceRegistry) {
		status, code = 409, "device_selection_changed"
	} else if errors.Is(err, orderdraft.ErrUnavailable) {
		status = 409
	}
	httputil.RespondJSON(w, status, map[string]string{"code": code, "error": "Не удалось сохранить выбор устройств. Обновите данные и повторите."})
}
func (h *Handler) HandleDeviceDecreaseView(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Unauthorized")
		return
	}
	if h.r1Periods == nil {
		decreaseError(w, errors.New("r1_not_bound"))
		return
	}
	v, err := h.r1Periods.DeviceDecreaseView(r.Context(), owner.String())
	if err != nil {
		decreaseError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, v)
}
func (h *Handler) HandleCancelDeviceSlot(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Unauthorized")
		return
	}
	if h.r1Periods == nil {
		decreaseError(w, errors.New("r1_not_bound"))
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128*1024))
	if err != nil || recovery.ValidateJSONStructure(raw) != nil {
		decreaseError(w, orderdraft.ErrInvalid)
		return
	}
	var c v1candidate.DeviceDecreaseCommand
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil {
		decreaseError(w, orderdraft.ErrInvalid)
		return
	}
	plan, err := h.r1Periods.ScheduleDeviceDecrease(r.Context(), owner.String(), c)
	if err != nil {
		decreaseError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, plan)
}
