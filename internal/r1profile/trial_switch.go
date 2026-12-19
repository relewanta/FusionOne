package r1profile

import (
	"io"
	"net/http"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/httputil"
	"time"
)

func (s *CanonicalIngress) trialSwitch(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		var enabled bool
		var revision int64
		err := s.security.DB().QueryRowContext(r.Context(), `SELECT trial_enabled,revision FROM benefit_configuration WHERE singleton`).Scan(&enabled, &revision)
		if err != nil {
			httputil.RespondError(w, 409, "trial_configuration_unavailable")
			return
		}
		httputil.RespondJSON(w, 200, map[string]any{"enabled": enabled, "revision": revision})
		return
	}
	var req struct {
		ID       string `json:"id"`
		Enabled  bool   `json:"enabled"`
		Revision int64  `json:"revision"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil || decodeRuntimeJSON(string(raw), &req) != nil {
		httputil.RespondError(w, 400, "invalid_configuration")
		return
	}
	runtime, err := v1candidate.NewLegalBenefitRuntime(r.Context(), s.allocator, canonicalPaidConsentAuthority{}, "owner-trial-switch", time.Second)
	if err == nil {
		err = runtime.SetTrialEnabled(r.Context(), req.ID, "owner_trial_switch", req.Enabled, req.Revision)
	}
	if err != nil {
		httputil.RespondError(w, 409, "trial_configuration_or_budget_unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
