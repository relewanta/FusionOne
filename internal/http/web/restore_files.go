package web

import (
	"context"
	"net/http"
	"time"

	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/service"
)

type restoreFilePolicyKey struct{}

// Hold the primary epoch fence through authorization and the actual file read.
// The private context snapshot avoids nested primary-pool reads under the fence.
func (h *Handler) serveRestoreFile(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if _, ok := r.Context().Value(restoreFilePolicyKey{}).(auth.RestoreSessionPolicy); ok {
		return false
	}
	source, ok := h.r1Sessions.(service.RestoreLinkSource)
	if !ok {
		httputil.RespondError(w, 503, "restore_file_unavailable")
		return true
	}
	p, err := h.currentRestorePolicy(r.Context())
	if err != nil {
		httputil.RespondError(w, 503, "restore_file_unavailable")
		return true
	}
	handled := false
	err = source.WithCurrentEpoch(r.Context(), p.Epoch, h.authNow(), func(bound context.Context) error {
		handled = true
		present := false
		for _, name := range []string{"admin_token", "user_token"} {
			c, e := r.Cookie(name)
			if e == http.ErrNoCookie {
				continue
			}
			present = true
			if e == nil {
				if name == "admin_token" {
					_, e = p.ValidateAdmin(c.Value, h.cfg.JWTAdminSecret, h.authNow())
				} else {
					_, e = p.ValidateUser(c.Value, h.cfg.JWTUserSecret, h.authNow())
				}
			}
			if e != nil {
				httputil.RespondError(w, 401, "session_unavailable")
				return nil
			}
		}
		if !present && r.URL.Query().Get("ticket") == "" {
			httputil.RespondError(w, 401, "session_unavailable")
			return nil
		}
		h.HandleGetFile(w, r.WithContext(context.WithValue(bound, restoreFilePolicyKey{}, p)))
		return nil
	})
	if err != nil && !handled {
		httputil.RespondError(w, 503, "restore_file_unavailable")
	}
	return true
}
func (h *Handler) validateFileTicket(r *http.Request, id, ticket string) error {
	if p, ok := r.Context().Value(restoreFilePolicyKey{}).(auth.RestoreSessionPolicy); ok {
		return p.ValidateFileDownload(h.cfg.JWTUserSecret, id, ticket, h.authNow())
	}
	return auth.ValidateFileDownload(h.cfg.JWTUserSecret, id, ticket, time.Now())
}
func (h *Handler) issueFileTicket(r *http.Request, id string) (string, error) {
	if p, ok := r.Context().Value(restoreFilePolicyKey{}).(auth.RestoreSessionPolicy); ok {
		return p.IssueFileDownload(h.cfg.JWTUserSecret, id, h.authNow())
	}
	return auth.GenerateFileDownload(h.cfg.JWTUserSecret, id, time.Now())
}
