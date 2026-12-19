package r1profile

import (
	"context"
	"mime"
	"net/http"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/storage"
	"time"
)

// Existing private browser media and short-lived Telegram download capabilities.
// A capability is file-only, epoch-bound and cannot authenticate any other route.
func (s *CanonicalIngress) supportFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	id := r.PathValue("id")
	if !validSupportID(id) {
		http.NotFound(w, r)
		return
	}
	serve := func(w http.ResponseWriter, r *http.Request) {
		f, err := s.support.R1SupportFile(r.Context(), id)
		if err != nil {
			supportError(w, err)
			return
		}
		if r.URL.Query().Get("download") == "link" {
			policy, err := s.policy(r.Context())
			if err != nil {
				unavailable(w)
				return
			}
			ticket, err := policy.IssueFileDownload(s.c.Config.JWTUserSecret, id, s.c.Now())
			if err != nil {
				unavailable(w)
				return
			}
			httputil.RespondJSON(w, 200, map[string]string{"url": "/api/files/" + id + "?download=1&ticket=" + ticket, "file_name": f.Name})
			return
		}
		store, err := storage.NewManager(s.c.Config)
		if err != nil {
			unavailable(w)
			return
		}
		file, err := store.OpenLocalFile(r.Context(), f.Key)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != f.Size {
			unavailable(w)
			return
		}
		disposition := "attachment"
		if r.URL.Query().Get("download") == "" && (f.MIME == "image/png" || f.MIME == "image/jpeg" || f.MIME == "image/webp" || f.MIME == "video/mp4") {
			disposition = "inline"
		}
		w.Header().Set("Content-Type", f.MIME)
		w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": f.Name}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
		http.ServeContent(w, r, f.Name, info.ModTime(), file)
	}
	if ticket := r.URL.Query().Get("ticket"); ticket != "" {
		if r.URL.Query().Get("download") != "1" {
			unauthorized(w)
			return
		}
		policy, err := s.policy(r.Context())
		if err != nil || policy.ValidateFileDownload(s.c.Config.JWTUserSecret, id, ticket, s.c.Now()) != nil {
			unauthorized(w)
			return
		}
		ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "support-file-download", AccountID: id})
		ctx = context.WithValue(ctx, supportSessionKey{}, supportSession{epoch: policy.Epoch, fileID: id, fileAuthorize: func(now time.Time, epoch string, completed time.Time) error {
			current := policy
			current.Epoch = epoch
			current.CompletedAt = completed
			return current.ValidateFileDownload(s.c.Config.JWTUserSecret, id, ticket, now)
		}})
		// Validation above bounds the bearer; transaction authority rechecks the
		// current root epoch/hold and exact file scope before returning metadata.
		serve(w, r.WithContext(ctx))
		return
	}
	if _, err := r.Cookie("admin_token"); err == nil {
		s.supportStaff(serve)(w, r)
		return
	}
	s.supportUser(serve)(w, r)
}
