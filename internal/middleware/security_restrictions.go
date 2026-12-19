package middleware

import (
	"net/http"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
)

// Installed inside the current-epoch gate and outside ALL candidate routes.
func SecurityRestrictions(repo *repository.Repository, adminSecret, userSecret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, name := range []string{"admin_token", "user_token"} {
				cookie, err := r.Cookie(name)
				if err == http.ErrNoCookie {
					continue
				}
				denied := true
				if err == nil {
					if name == "admin_token" {
						claims, e := auth.ValidateJWT(cookie.Value, adminSecret)
						err = e
						if err == nil {
							denied, err = repo.AdminSecurityDenied(r.Context(), claims.ID)
						}
					} else {
						claims, e := auth.ValidateUserJWT(cookie.Value, userSecret)
						err = e
						if err == nil {
							denied, err = repo.SecurityDenied(r.Context(), "user", claims.UserID.String())
						}
					}
				}
				if err != nil || denied {
					httputil.RespondError(w, 403, "security_recovery_owner_review_required")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
