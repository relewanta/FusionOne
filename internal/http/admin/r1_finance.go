package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"remnawave-fusion/internal/recovery"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/httputil"
)

type ownerFinancialReader interface {
	Finance(context.Context, time.Time, time.Time) (v1candidate.FinancialSummary, error)
}

func (h *Handler) handleR1Finance(w http.ResponseWriter, r *http.Request, query url.Values) {
	if actor.FromContext(r.Context()).Authorize(actor.Owner, "") != nil {
		httputil.RespondError(w, 403, "owner_required")
		return
	}
	if r.Method != http.MethodGet {
		httputil.RespondError(w, 405, "method_not_allowed")
		return
	}
	expected := 3
	includeTest := false
	if values, ok := query["include_test"]; ok {
		if len(values) != 1 || values[0] != "true" {
			httputil.RespondError(w, 400, "invalid_finance_window")
			return
		}
		includeTest = true
		expected++
	}
	if len(query) != expected || len(query["view"]) != 1 || query.Get("view") != "finance" || len(query["from"]) != 1 || len(query["to"]) != 1 {
		httputil.RespondError(w, 400, "invalid_finance_window")
		return
	}
	from, fromErr := time.Parse(time.RFC3339Nano, query.Get("from"))
	to, toErr := time.Parse(time.RFC3339Nano, query.Get("to"))
	if fromErr != nil || toErr != nil {
		httputil.RespondError(w, 400, "invalid_finance_window")
		return
	}
	port, ok := h.r1Operations.(ownerFinancialReader)
	if !ok {
		httputil.RespondError(w, 503, "canonical_finance_unavailable")
		return
	}
	var view v1candidate.FinancialSummary
	var err error
	if includeTest {
		scoped, ok := h.r1Operations.(interface {
			FinanceIncludingTest(context.Context, time.Time, time.Time) (v1candidate.FinancialSummary, error)
		})
		if !ok {
			httputil.RespondError(w, 503, "canonical_finance_unavailable")
			return
		}
		view, err = scoped.FinanceIncludingTest(r.Context(), from, to)
	} else {
		view, err = port.Finance(r.Context(), from, to)
	}
	if err != nil {
		status, code := 503, "canonical_finance_unavailable"
		if errors.Is(err, actor.ErrForbidden) {
			status, code = 403, "owner_required"
		}
		if errors.Is(err, orderdraft.ErrInvalid) {
			status, code = 400, "invalid_finance_window"
		}
		httputil.RespondError(w, status, code)
		return
	}
	httputil.RespondJSON(w, 200, view)
}

type ownerFinanceSettings interface {
	FinanceSettings(context.Context) (v1candidate.FinanceSettings, error)
	SaveFinanceSettings(context.Context, v1candidate.FinanceSettings) (v1candidate.FinanceSettings, error)
}

func (h *Handler) handleR1FinanceSettings(w http.ResponseWriter, r *http.Request, query url.Values) {
	if actor.FromContext(r.Context()).Authorize(actor.Owner, "") != nil {
		httputil.RespondError(w, 403, "owner_required")
		return
	}
	if len(query) != 1 || len(query["view"]) != 1 {
		httputil.RespondError(w, 400, "invalid_finance_settings")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		httputil.RespondError(w, 405, "method_not_allowed")
		return
	}
	port, ok := h.r1Operations.(ownerFinanceSettings)
	if !ok {
		httputil.RespondError(w, 503, "canonical_finance_unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var result v1candidate.FinanceSettings
	var err error
	if r.Method == http.MethodGet {
		result, err = port.FinanceSettings(ctx)
	} else {
		var command v1candidate.FinanceSettings
		raw, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
		if readErr != nil || recovery.ValidateJSONStructure(raw) != nil {
			httputil.RespondError(w, 400, "invalid_finance_settings")
			return
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || len(fields) != 3 {
			httputil.RespondError(w, 400, "invalid_finance_settings")
			return
		}
		for _, key := range []string{"revision", "platega_fee_bps", "expenses"} {
			value, ok := fields[key]
			if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				httputil.RespondError(w, 400, "invalid_finance_settings")
				return
			}
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&command) != nil {
			httputil.RespondError(w, 400, "invalid_finance_settings")
			return
		}
		result, err = port.SaveFinanceSettings(ctx, command)
	}
	if err != nil {
		status, code := 503, "canonical_finance_unavailable"
		if errors.Is(err, actor.ErrForbidden) {
			status, code = 403, "owner_required"
		}
		if errors.Is(err, orderdraft.ErrInvalid) {
			status, code = 400, "invalid_finance_settings"
		}
		if errors.Is(err, v1candidate.ErrFinanceConflict) {
			status, code = 409, "finance_settings_conflict"
		}
		httputil.RespondError(w, status, code)
		return
	}
	httputil.RespondJSON(w, 200, result)
}
