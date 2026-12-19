package http

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"remnawave-fusion/internal/container"
	"strings"
	"time"
)

// RegisterPrivateMetrics registers the same private route for explicit candidate profiles.
func RegisterPrivateMetrics(routes interface {
	HandleFunc(string, func(http.ResponseWriter, *http.Request))
}, app *container.Container) {
	routes.HandleFunc("GET /metrics", metrics(app))
}

// Private metrics carry no user identifiers and are disabled without a separate
// secret. The frontend proxy deliberately does not expose this route.
func metrics(app *container.Container) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := app.Config.MetricsToken
		if len(token) < 32 {
			http.NotFound(w, r)
			return
		}
		supplied := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(supplied), []byte(token)) != 1 {
			http.Error(w, "Unauthorized", 401)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if app.State == nil || app.State.Client() == nil {
			http.Error(w, "Metrics unavailable", 503)
			return
		}
		raw, err := app.State.Client().Info(ctx, "errorstats").Result()
		if err != nil {
			http.Error(w, "Metrics unavailable", 503)
			return
		}
		oom, err := redisOOMErrors(raw)
		if err != nil {
			http.Error(w, "Metrics unavailable", 503)
			return
		}
		if app.OperationalMetrics != nil {
			m, err := app.OperationalMetrics.ReadOperationalMetrics(ctx)
			if err != nil {
				http.Error(w, "Metrics unavailable", 503)
				return
			}
			w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			hold := 0
			if m.SecurityRecoveryHold {
				hold = 1
			}
			fmt.Fprintf(w, "# TYPE fusion_redis_oom_errors_total counter\nfusion_redis_oom_errors_total %d\n", oom)
			fmt.Fprintf(w, "fusion_paid_orders_pending %d\nfusion_oldest_paid_order_seconds %g\nfusion_due_accounts %d\nfusion_oldest_due_seconds %g\nfusion_remote_write_unknown %d\nfusion_remote_write_unknown_age_seconds %g\nfusion_security_recovery_hold %d\nfusion_sales_paused_scopes %d\nfusion_checkout_inflight %d\nfusion_db_pool_in_use %d\nfusion_db_pool_max %d\n", m.PaidUnapplied, m.PaidOldestSeconds, m.DueAccounts, m.DueOldestSeconds, m.RemoteUnknown, m.RemoteUnknownOldestSeconds, hold, m.SalesPausedScopes, m.CheckoutInFlight, m.PoolInUse, m.PoolMax)
			return
		}
		if app.Repo == nil {
			http.Error(w, "Metrics unavailable", 503)
			return
		}
		m, err := app.Repo.OperationalMetrics(ctx)
		if err != nil {
			http.Error(w, "Metrics unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, "# TYPE fusion_redis_oom_errors_total counter\nfusion_redis_oom_errors_total %d\n", oom)
		fmt.Fprintf(w, "fusion_paid_orders_pending %d\nfusion_notifications_pending %d\nfusion_support_notifications_pending %d\nfusion_vpn_sync_pending %d\nfusion_oldest_paid_order_seconds %.0f\nfusion_bypass_sync_age_seconds %.0f\n", m.PaidOrders, m.Notifications, m.SupportNotifications, m.VPNSync, m.OldestPaidOrderSeconds, m.BypassSyncAgeSeconds)
	}
}
