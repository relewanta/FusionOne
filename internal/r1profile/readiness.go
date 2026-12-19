package r1profile

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
)

type readinessReport struct {
	Runtime string          `json:"runtime"`
	Scope   string          `json:"scope"`
	Ready   bool            `json:"ready"`
	Reason  string          `json:"reason,omitempty"`
	Checks  map[string]bool `json:"checks"`
	// Service readiness is not acceptance of payments, native VPN or release gates.
	ProductionReady bool `json:"production_ready"`
}

func (s *Startup) checkReadiness(ctx context.Context) readinessReport {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out := readinessReport{Runtime: "r1", Scope: "canonical_ingress", Checks: map[string]bool{"database": false, "schema": false, "authentication": false, "redis": false, "recovery": false, "owner_bootstrap": false, "business_policy": s.businessPolicyReady, "telegram_webhook": s.telegramWebhook != nil && s.telegramWebhook.Registered()}}
	if s.db != nil && s.db.PingContext(ctx) == nil {
		out.Checks["database"] = true
		out.Checks["schema"] = v1candidate.Verify(ctx, s.db, v1candidate.Fingerprint()) == nil
		if out.Checks["schema"] {
			var owner bool
			if s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_users WHERE role='admin')`).Scan(&owner) == nil {
				out.Checks["owner_bootstrap"] = owner
			}
		}
	}
	if s.auth != nil && s.ingress != nil {
		out.Checks["authentication"] = true
		if sm := s.auth.c.State; sm != nil && sm.Client() != nil {
			out.Checks["redis"] = sm.Client().Ping(ctx).Err() == nil
		}
		_, err := s.auth.policy(ctx)
		out.Checks["recovery"] = err == nil
	}
	out.Ready = true
	for name, ok := range out.Checks {
		// Optional capabilities are reported without blocking the base service.
		if name != "business_policy" && name != "telegram_webhook" {
			out.Ready = out.Ready && ok
		}
	}
	if !out.Ready {
		out.Reason = "canonical_consumers_unavailable"
	}
	return out
}

func (s *Startup) serveReadiness(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	out := s.checkReadiness(r.Context())
	if !out.Ready {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	_ = json.NewEncoder(w).Encode(out)
}
