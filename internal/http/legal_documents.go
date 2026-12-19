package http

import (
	"net/http"
	"remnawave-fusion/internal/db/v1candidate"
)

// Explicit profile binding only. Bytes come from an approved immutable archive,
// never a URL fetch, redirect, working file or mutable current settings content.
func RegisterLegalDocuments(routes *http.ServeMux, archive *v1candidate.LegalArchive) error {
	if routes == nil || archive == nil {
		return v1candidate.ErrLegalRevision
	}
	routes.HandleFunc("GET /api/public/legal/{version}/{kind}", func(w http.ResponseWriter, r *http.Request) {
		text, hash, err := archive.Document(r.Context(), r.PathValue("version"), r.PathValue("kind"))
		if err != nil {
			http.Error(w, "legal document unavailable", http.StatusNotFound)
			return
		}
		etag := `"` + hash + `"`
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write([]byte(text))
	})
	return nil
}
