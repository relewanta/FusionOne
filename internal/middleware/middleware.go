package middleware

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"remnawave-fusion/internal/domain/actor"
	"strconv"
	"strings"
	"time"

	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
)

type contextKey string

const ClaimsContextKey contextKey = "admin_claims"
const UserClaimsContextKey contextKey = "user_claims"

func GetAdminClaims(ctx context.Context) *auth.AdminClaims {
	if claims, ok := ctx.Value(ClaimsContextKey).(*auth.AdminClaims); ok {
		return claims
	}
	return nil
}

func GetUserClaims(ctx context.Context) *auth.UserClaims {
	if claims, ok := ctx.Value(UserClaimsContextKey).(*auth.UserClaims); ok {
		return claims
	}
	return nil
}

// normalizeOrigin приводит адрес из конфига (https://example.com/) к виду заголовка Origin.
func normalizeOrigin(raw string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "/"))
}

// hostOf возвращает имя хоста (без схемы и порта, в нижнем регистре) из адреса конфига.
func hostOf(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// requestHost возвращает имя хоста запроса (без порта, в нижнем регистре).
func requestHost(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

// CORS разрешает кросс-доменные запросы только с доменов проекта.
// Админский API доступен только с ADMIN_DOMAIN, остальной API с USER_DOMAIN и LANDING_DOMAIN.
// Запросы без Origin (тот же домен, серверные вызовы) заголовков CORS не получают.
func CORS(cfg *config.Config) func(http.Handler) http.Handler {
	userOrigin := normalizeOrigin(cfg.UserDomain)
	landingOrigin := normalizeOrigin(cfg.LandingDomain)
	adminOrigin := normalizeOrigin(cfg.AdminDomain)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			origin := normalizeOrigin(r.Header.Get("Origin"))

			allowed := false
			switch {
			case strings.HasPrefix(path, "/payment"):
				// Server-to-server webhook, CORS не нужен
			case strings.HasPrefix(path, "/api/admin"):
				allowed = origin != "" && origin == adminOrigin
			default:
				allowed = origin != "" && (origin == userOrigin || (landingOrigin != "" && origin == landingOrigin))
			}

			w.Header().Add("Vary", "Origin")
			if allowed {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Expose-Headers", "X-Support-Has-More, X-Support-Total, X-Support-Open, X-Support-Unread")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Idempotency-Key")
			}

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusOK)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// userSidePath: маршруты пользователей, платежей и Telegram. Им не место на админском домене и на лендинге.
func userSidePath(path string) bool {
	for _, prefix := range []string{"/payment/", "/tg/", "/api/user/", "/api/auth/", "/api/sub/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func adminAPIPath(path string) bool {
	return path == "/api/admin" || strings.HasPrefix(path, "/api/admin/")
}

// HostGuard дублирует разделение доменов, настроенное в reverse proxy, на уровне приложения:
//   - /api/admin/* отвечает только на ADMIN_DOMAIN;
//   - на ADMIN_DOMAIN и на LANDING_DOMAIN закрыты маршруты пользователей, платежей и Telegram
//     (на лендинге заодно закрыт админский API).
//
// Если ADMIN_DOMAIN не задан (локальная разработка) или совпадает с USER_DOMAIN
// (всё на одном домене), соответствующие правила не применяются.
func HostGuard(cfg *config.Config) func(http.Handler) http.Handler {
	userHost := hostOf(cfg.UserDomain)
	adminHost := hostOf(cfg.AdminDomain)
	landingHost := hostOf(cfg.LandingDomain)

	splitAdmin := adminHost != "" && adminHost != userHost
	splitLanding := landingHost != "" && landingHost != userHost

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host := requestHost(r)
			path := r.URL.Path

			if splitAdmin {
				if host == adminHost && userSidePath(path) {
					http.NotFound(w, r)
					return
				}
				if host != adminHost && adminAPIPath(path) {
					http.NotFound(w, r)
					return
				}
			}
			if splitLanding && host == landingHost && (userSidePath(path) || adminAPIPath(path)) {
				http.NotFound(w, r)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-XSS-Protection", "1; mode=block")
		w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

		// Разрешаем Telegram WebApp встраиваться во фреймы Telegram Web и Desktop
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'self' https://web.telegram.org https://*.telegram.org https://*.t.me")

		next.ServeHTTP(w, r)
	})
}

func GlobalRateLimit(sm *state.Manager) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || r.URL.Path == "/metrics" {
				next.ServeHTTP(w, r)
				return
			}
			if sm != nil {
				ip := httputil.GetRealIP(r)
				if !sm.IncrementRateLimit("global_limit:"+ip, 300, time.Minute) {
					http.Error(w, `{"error":"Too many requests"}`, http.StatusTooManyRequests)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func Timeout(duration time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.TimeoutHandler(next, duration, `{"error":"Request Timeout"}`)
	}
}

func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteNoneMode,
		MaxAge:   -1,
	})
}

func AdminAuth(secret string, next http.HandlerFunc, admins repository.AdminUserRepository) http.HandlerFunc {
	return AdminAuthWithService(secret, next, admins, nil)
}

// AdminServiceBearerClaims validates the configured machine token and its
// private-network source. It never accepts arbitrary admin JWTs as bearer auth.
func AdminServiceBearerClaims(r *http.Request, cfg *config.Config, secret string) (string, *auth.AdminClaims, bool) {
	if cfg == nil || cfg.AdminServiceToken == "" || len(cfg.AdminServiceAllowedCIDRs) == 0 {
		return "", nil, false
	}
	parts := strings.SplitN(strings.TrimSpace(r.Header.Get("Authorization")), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", nil, false
	}
	token := strings.TrimSpace(parts[1])
	if subtle.ConstantTimeCompare([]byte(token), []byte(cfg.AdminServiceToken)) != 1 {
		return "", nil, false
	}
	remote, err := netip.ParseAddr(httputil.GetRealIP(r))
	if err != nil {
		return "", nil, false
	}
	remote = remote.Unmap()
	allowed := false
	for _, prefix := range cfg.AdminServiceAllowedCIDRs {
		if prefix.Contains(remote) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", nil, false
	}
	claims, err := auth.ValidateJWT(token, secret)
	if err != nil || claims.ID <= 0 || claims.Login != cfg.AdminServiceLogin || claims.Role != "admin" || claims.ExpiresAt == nil {
		return "", nil, false
	}
	return token, claims, true
}

func AdminAuthWithService(secret string, next http.HandlerFunc, admins repository.AdminUserRepository, cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		credential, claims, service := "", (*auth.AdminClaims)(nil), false
		cookie, cookieErr := r.Cookie("admin_token")
		if cookieErr == nil && cookie.Value != "" {
			credential = cookie.Value
			claims, _ = auth.ValidateJWT(credential, secret)
			if claims == nil {
				clearCookie(w, "admin_token")
				httputil.RespondError(w, http.StatusUnauthorized, "Сеанс истёк. Войдите заново.")
				return
			}
		} else {
			var ok bool
			credential, claims, ok = AdminServiceBearerClaims(r, cfg, secret)
			if !ok {
				httputil.RespondError(w, http.StatusUnauthorized, "Сеанс недействителен. Войдите заново.")
				return
			}
			service = true
		}
		if admins == nil {
			if !service {
				clearCookie(w, "admin_token")
			}
			httputil.RespondError(w, http.StatusUnauthorized, "Сеанс недействителен. Войдите заново.")
			return
		}
		admin, err := admins.GetByID(r.Context(), claims.ID)
		if err != nil || admin == nil || admin.ID <= 0 || (actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(admin.ID), Role: admin.Role}).Authorize(actor.Support, "") != nil {
			if !service {
				clearCookie(w, "admin_token")
			}
			httputil.RespondError(w, http.StatusUnauthorized, "Сеанс недействителен. Войдите заново.")
			return
		}
		if service && (admin.Login != cfg.AdminServiceLogin || admin.Role != "admin") {
			httputil.RespondError(w, http.StatusUnauthorized, "Сеанс недействителен. Войдите заново.")
			return
		}
		claims.Login = admin.Login
		claims.Role = admin.Role
		ctx := context.WithValue(r.Context(), ClaimsContextKey, claims)
		principal := actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(admin.ID), Role: admin.Role}
		expires := time.Time{}
		if claims.ExpiresAt != nil {
			expires = claims.ExpiresAt.Time
		}
		principal = principal.WithStaffSession(repository.SessionTokenDigest(credential), claims.SessionIssuedAt(), expires)
		ctx = actor.WithContext(ctx, principal)
		next(w, r.WithContext(ctx))
	}
}

func RequireAdmin(secret string, next http.HandlerFunc, admins repository.AdminUserRepository) http.HandlerFunc {
	return RequireAdminWithService(secret, next, admins, nil)
}

func RequireAdminWithService(secret string, next http.HandlerFunc, admins repository.AdminUserRepository, cfg *config.Config) http.HandlerFunc {
	return AdminAuthWithService(secret, func(w http.ResponseWriter, r *http.Request) {
		claims := GetAdminClaims(r.Context())
		if claims == nil || actor.FromContext(r.Context()).Authorize(actor.Owner, "") != nil {
			httputil.RespondError(w, http.StatusForbidden, "Нет прав для этого действия. Обновите страницу, чтобы проверить доступ.")
			return
		}
		next(w, r)
	}, admins, cfg)
}

func UserAuth(secret string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("user_token")
		if err != nil || cookie.Value == "" {
			http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}

		claims, err := auth.ValidateUserJWT(cookie.Value, secret)
		if err != nil {
			clearCookie(w, "user_token")
			http.Error(w, `{"error":"Invalid or expired token"}`, http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), UserClaimsContextKey, claims)
		ctx = actor.WithContext(ctx, actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: claims.UserID.String()})
		next(w, r.WithContext(ctx))
	}
}
