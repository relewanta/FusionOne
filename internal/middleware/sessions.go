package middleware

import (
	"net/http"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
	"strconv"
	"strings"
	"time"
)

func SessionSafety(cfg *config.Config, repo *repository.Repository) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			kind, name, secret := "", "", ""
			if adminAPIPath(path) && path != "/api/admin/login" {
				kind, name, secret = "admin", "admin_token", cfg.JWTAdminSecret
			}
			if strings.HasPrefix(path, "/api/user/") {
				kind, name, secret = "user", "user_token", cfg.JWTUserSecret
			}
			if kind == "" {
				next.ServeHTTP(w, r)
				return
			}
			cookie, err := r.Cookie(name)
			cookiePresent := err == nil
			token := ""
			if cookiePresent {
				token = cookie.Value
			}
			subject := ""
			issued := time.Time{}
			if kind == "admin" {
				var c *auth.AdminClaims
				if token != "" {
					c, _ = auth.ValidateJWT(token, secret)
				} else {
					token, c, _ = AdminServiceBearerClaims(r, cfg, secret)
				}
				if c != nil {
					if c.LocalPasswordOnly && !httputil.IsLoopbackClient(r) {
						if cookiePresent {
							clearCookie(w, name)
						}
						httputil.RespondError(w, http.StatusUnauthorized, "Локальная сессия доступна только с сервера")
						return
					}
					subject = strconv.Itoa(c.ID)
					issued = c.SessionIssuedAt()
				}
			} else {
				c, e := auth.ValidateUserJWT(token, secret)
				if e == nil {
					subject = c.UserID.String()
					issued = c.SessionIssuedAt()
				}
			}
			if subject == "" {
				next.ServeHTTP(w, r)
				return
			}
			revoked, err := repo.SessionRevoked(r.Context(), token, kind, subject, issued)
			if err != nil {
				httputil.RespondError(w, 503, "Не удалось проверить сеанс. Повторите запрос.")
				return
			}
			if revoked {
				if kind == "user" || cookiePresent {
					clearCookie(w, name)
				}
				httputil.RespondError(w, 401, "Сеанс завершён. Войдите заново.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// LocalAdminSessionOnly enforces the network binding of development Owner
// sessions in canonical ingress, which does not use the legacy SessionSafety
// wrapper. It leaves ordinary sessions and service bearer requests unchanged.
func LocalAdminSessionOnly(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if cookie, err := r.Cookie("admin_token"); err == nil && cookie.Value != "" {
				if claims, err := auth.ValidateJWT(cookie.Value, secret); err == nil && claims.LocalPasswordOnly && !httputil.IsLoopbackClient(r) {
					clearCookie(w, "admin_token")
					httputil.RespondError(w, http.StatusUnauthorized, "Локальная сессия доступна только с сервера")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
