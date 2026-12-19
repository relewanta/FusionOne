package middleware

import (
	"mime"
	"net/http"
	"net/url"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/httputil"
	"strings"
)

// Cookie authentication alone does not authorize writes from a different origin.
func AdminRequestSafety(cfg *config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !adminAPIPath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-store, private")
			w.Header().Set("Pragma", "no-cache")
			if r.Method == "GET" || r.Method == "HEAD" || r.Method == "OPTIONS" {
				next.ServeHTTP(w, r)
				return
			}
			origin := r.Header.Get("Origin")
			if origin != "" {
				allowed := false
				if expected := normalizeOrigin(cfg.AdminDomain); expected != "" {
					allowed = normalizeOrigin(origin) == expected
				} else {
					parsed, err := url.Parse(origin)
					allowed = err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && strings.EqualFold(parsed.Host, r.Host)
				}
				if !allowed {
					httputil.RespondError(w, 403, "Изменения разрешены только со страницы вашей админки")
					return
				}
			} else if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
				httputil.RespondError(w, 403, "Межсайтовый запрос отклонён")
				return
			}
			if r.ContentLength != 0 && (r.Method == "POST" || r.Method == "PUT") {
				mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || (mediaType != "application/json" && !((r.URL.Path == "/api/admin/support/reply" || r.URL.Path == "/api/admin/guide-images") && mediaType == "multipart/form-data")) {
					httputil.RespondError(w, 415, "Используйте JSON или разрешённую форму загрузки")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
