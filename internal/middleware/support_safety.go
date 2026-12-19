package middleware

import (
	"mime"
	"net/http"
	"net/url"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/httputil"
	"strings"
)

func SupportRequestSafety(cfg *config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/api/user/") && !strings.HasPrefix(r.URL.Path, "/api/auth/") {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-store, private")
			if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
				if raw := r.Header.Get("Origin"); raw != "" {
					origin, err := url.Parse(raw)
					allowed := err == nil && (origin.Scheme == "http" || origin.Scheme == "https") && strings.EqualFold(origin.Host, r.Host)
					for _, base := range []string{cfg.UserDomain, cfg.MiniAppURL} {
						u, e := url.Parse(base)
						if e == nil && u.Host != "" && origin != nil && origin.Scheme == u.Scheme && strings.EqualFold(origin.Host, u.Host) {
							allowed = true
						}
					}
					if !allowed {
						httputil.RespondError(w, 403, "Межсайтовый запрос отклонён")
						return
					}
				} else if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
					httputil.RespondError(w, 403, "Межсайтовый запрос отклонён")
					return
				}
				content, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if r.ContentLength != 0 && (err != nil || (content != "application/json" && !(content == "multipart/form-data" && r.URL.Path == "/api/user/support/messages"))) {
					httputil.RespondError(w, 415, "Нужен JSON или форма вложения")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
