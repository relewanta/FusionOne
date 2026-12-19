package web

import (
	"net/http"
	"os"
)

const fallbackLogo = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="16" fill="#09090b"/><path d="M18 16h8v14l15-14h10L32 34l19 14H40L26 37v11h-8z" fill="#22d3ee"/></svg>`

func serveFallbackLogo(w http.ResponseWriter, r *http.Request) {
	if data, err := os.ReadFile("./static/logo.png"); err == nil && len(data) > 0 && len(data) <= 5*1024*1024 && http.DetectContentType(data) == "image/png" {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(data)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(fallbackLogo))
}
