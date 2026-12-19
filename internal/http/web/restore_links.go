package web

import (
	"fmt"
	"net/http"
	"time"

	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/service"
)

func (h *Handler) WithR1AccountLinks(base *service.AccountLinkService) (*Handler, error) {
	if h == nil || h.r1Sessions == nil || base == nil {
		return nil, auth.ErrRestoreSession
	}
	source, ok := h.r1Sessions.(service.RestoreLinkSource)
	if !ok {
		return nil, auth.ErrRestoreSession
	}
	links, err := base.WithR1RestoreSessions(source, h.authNow)
	if err != nil {
		return nil, err
	}
	clone := *h
	clone.r1Links = links
	return &clone, nil
}

// WithR1AccountLinkSessions binds only Telegram account linking to the current
// restore-session epoch. Unlike the full OTP binding, it does not require an
// email delivery adapter because creating a Telegram link sends no OTP.
func (h *Handler) WithR1AccountLinkSessions(source service.RestoreLinkSource, base *service.AccountLinkService, now func() time.Time) (*Handler, error) {
	if h == nil || h.cfg == nil || len(h.cfg.JWTUserSecret) < 32 || source == nil || base == nil || now == nil {
		return nil, auth.ErrRestoreSession
	}
	links, err := base.WithR1RestoreSessions(source, now)
	if err != nil {
		return nil, err
	}
	clone := *h
	clone.r1Sessions = source
	clone.authNow = now
	clone.r1Links = links
	return &clone, nil
}
func (h *Handler) handleRestoreTelegramLink(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.r1Links == nil || h.getBotUsername() == "" {
		httputil.RespondError(w, 503, "restore_link_unavailable")
		return
	}
	policy, err := h.currentRestorePolicy(r.Context())
	if err != nil {
		httputil.RespondError(w, 503, "restore_session_unavailable")
		return
	}
	cookie, err := r.Cookie("user_token")
	if err != nil {
		httputil.RespondError(w, 401, "session_unavailable")
		return
	}
	claims, err := policy.ValidateUser(cookie.Value, h.cfg.JWTUserSecret, h.authNow())
	if err != nil {
		httputil.RespondError(w, 401, "session_unavailable")
		return
	}
	id, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, 401, "session_unavailable")
		return
	}
	if !h.state.IncrementRateLimit("tg_link_req:"+httputil.GetRealIP(r), 5, 10*time.Minute) {
		httputil.RespondError(w, 429, "too_many_requests")
		return
	}
	token, err := h.r1Links.GenerateTelegramLinkToken(r.Context(), id)
	if err != nil {
		httputil.RespondError(w, 503, "restore_link_unavailable")
		return
	}
	if _, err = h.restorePolicy(r.Context(), policy.Epoch); err != nil {
		httputil.RespondError(w, 503, "restore_session_unavailable")
		return
	}
	httputil.RespondJSON(w, 200, map[string]string{"link": fmt.Sprintf("https://t.me/%s?start=%s", h.getBotUsername(), token)})
}
