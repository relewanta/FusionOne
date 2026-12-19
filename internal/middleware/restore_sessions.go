package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/httputil"
)

type RestoreSessionSource interface {
	ReadSessionPolicy(context.Context) (auth.RestoreSessionPolicy, error)
}

// RestoreSessionGate wraps the entire candidate ingress, including paths such
// as /api/files outside user middleware. A held/unavailable recovery state
// blocks before any downstream handler. It must be combined with current role,
// ban/revocation checks; a valid epoch is not permission to act. Issuers and
// non-HTTP consumers still need explicit migration before T093 acceptance.
// No path exemption or implicit legacy fallback is installed here.
func RestoreSessionGate(source RestoreSessionSource, adminSecret, userSecret string, now func() time.Time) (func(http.Handler) http.Handler, error) {
	if source == nil || len(adminSecret) < 32 || len(userSecret) < 32 || now == nil {
		return nil, auth.ErrRestoreSession
	}
	return func(next http.Handler) http.Handler {
		var reportedUnavailable atomic.Bool
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			policy, err := source.ReadSessionPolicy(r.Context())
			at := now()
			availableErr := policy.Available(at)
			if err != nil || availableErr != nil {
				if reportedUnavailable.CompareAndSwap(false, true) {
					cause := "policy_unavailable"
					if err != nil {
						cause = "policy_read_failed"
						attrs := []any{"cause", cause, "error_type", reflect.TypeOf(err).String()}
						var pqErr *pq.Error
						if errors.As(err, &pqErr) {
							attrs = append(attrs, "sqlstate", string(pqErr.Code))
						}
						slog.Warn("restore session ingress blocked", attrs...)
					} else {
						epochValid := false
						if epoch, parseErr := uuid.Parse(policy.Epoch); parseErr == nil && epoch != uuid.Nil && epoch.String() == policy.Epoch {
							epochValid = true
						}
						slog.Warn("restore session ingress blocked", "cause", cause, "hold", policy.Hold, "epoch_present", policy.Epoch != "", "epoch_valid", epochValid, "completed_at_present", !policy.CompletedAt.IsZero(), "completed_at_future", policy.CompletedAt.After(at), "clock_skew_known", policy.ClockSkewKnown, "clock_skew_nonnegative", policy.AllowedClockSkew >= 0, "clock_skew_ns", policy.AllowedClockSkew.Nanoseconds(), "now_nonzero", !at.IsZero())
					}
				}
				w.Header().Set("Cache-Control", "no-store")
				httputil.RespondError(w, 503, "recovery_session_unavailable")
				return
			}
			// Check both presented session cookies. In particular, direct file handlers
			// cannot accept an old cookie merely because they bypass /api/user checks.
			for _, name := range []string{"admin_token", "user_token"} {
				cookie, e := r.Cookie(name)
				if e == http.ErrNoCookie {
					continue
				}
				valid := e == nil && cookie.Value != ""
				if valid {
					if name == "admin_token" {
						_, e = policy.ValidateAdmin(cookie.Value, adminSecret, at)
					} else {
						_, e = policy.ValidateUser(cookie.Value, userSecret, at)
					}
					valid = e == nil
				}
				if !valid {
					clearCookie(w, name)
					w.Header().Set("Cache-Control", "no-store")
					httputil.RespondError(w, 401, "restore_session_reauthentication_required")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}, nil
}
