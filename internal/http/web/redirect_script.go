package web

import (
	_ "embed"
	"net/http"
)

//go:embed app_redirect.js
var appRedirectScript []byte

func (h *Handler) HandleAppRedirectScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(appRedirectScript)
}
