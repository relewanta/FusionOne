package web

import (
	"database/sql"
	"net/http"
	"time"

	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/httputil"
)

func (h *Handler) handleRestoreMiniApp(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		httputil.RespondError(w, 405, "method_not_allowed")
		return
	}
	var req struct {
		InitData string `json:"initData"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
		httputil.RespondError(w, 400, "invalid_assertion")
		return
	}
	if req.InitData == "" {
		httputil.RespondError(w, 400, "invalid_assertion")
		return
	}
	policy, err := h.currentRestorePolicy(r.Context())
	if err != nil {
		httputil.RespondError(w, 503, "restore_session_unavailable")
		return
	}
	now := h.authNow
	ttl := time.Duration(h.cfg.TelegramExchangeTTLSeconds) * time.Second
	if cookie, e := r.Cookie("user_token"); e == nil {
		if claims, e := policy.ValidateUser(cookie.Value, h.cfg.JWTUserSecret, now()); e == nil && claims.SessionFamily != "" {
			revoked, e := h.repo.SessionRevokedAt(r.Context(), cookie.Value, "user", claims.UserID.String(), claims.SessionIssuedAt(), now())
			if e != nil || revoked {
				httputil.RespondError(w, 401, "session_unavailable")
				return
			}
			asserted, e := auth.ValidateTelegramAssertion(req.InitData, h.cfg.BotToken, now(), ttl, claims.SessionFamily)
			account, lookup := h.repo.User.GetByID(r.Context(), claims.UserID)
			if e == nil && policy.TelegramFresh(asserted.AuthDate, now()) == nil && lookup == nil && account != nil && account.TelegramID.Valid && account.TelegramID.Int64 == asserted.ID {
				denied, e := h.repo.SecurityDenied(r.Context(), "user", account.ID.String())
				if e != nil || denied {
					httputil.RespondError(w, 401, "session_unavailable")
					return
				}
				if _, e = h.restorePolicy(r.Context(), policy.Epoch); e != nil {
					httputil.RespondError(w, 503, "restore_session_unavailable")
					return
				}
				httputil.RespondJSON(w, 200, map[string]any{"success": true, "user_id": claims.UserID.String()})
				return
			}
		}
	}
	asserted, err := auth.ValidateTelegramAssertion(req.InitData, h.cfg.BotToken, now(), ttl, "")
	if err != nil || policy.TelegramFresh(asserted.AuthDate, now()) != nil {
		httputil.RespondError(w, 401, "assertion_unavailable")
		return
	}
	existing, err := h.repo.User.GetByTelegramID(r.Context(), asserted.ID)
	if err != nil && err != sql.ErrNoRows {
		httputil.RespondError(w, 503, "session_unavailable")
		return
	}
	sessionTTL := time.Duration(h.cfg.TelegramSessionTTLSeconds) * time.Second
	if existing != nil {
		denied, e := h.repo.SecurityDenied(r.Context(), "user", existing.ID.String())
		if e != nil || denied {
			httputil.RespondError(w, 401, "session_unavailable")
			return
		}
		prior, e := policy.IssueMiniApp(h.cfg.JWTUserSecret, existing.ID, asserted.Family, asserted.AuthDate, now(), sessionTTL)
		if e != nil {
			httputil.RespondError(w, 503, "session_policy_unavailable")
			return
		}
		revoked, e := h.repo.SessionRevokedAt(r.Context(), prior, "user", existing.ID.String(), asserted.AuthDate, now())
		if e != nil || revoked {
			httputil.RespondError(w, 401, "session_unavailable")
			return
		}
	}
	if _, err = h.restorePolicy(r.Context(), policy.Epoch); err != nil {
		httputil.RespondError(w, 503, "restore_session_unavailable")
		return
	}
	name := asserted.Username
	if name == "" {
		name = asserted.FirstName
	}
	user, err := h.repo.User.EnsureUserTelegram(r.Context(), asserted.ID, name)
	if err != nil {
		httputil.RespondError(w, 503, "profile_unavailable")
		return
	}
	denied, e := h.repo.SecurityDenied(r.Context(), "user", user.ID.String())
	if e != nil || denied {
		httputil.RespondError(w, 401, "session_unavailable")
		return
	}
	current, err := h.restorePolicy(r.Context(), policy.Epoch)
	if err != nil {
		httputil.RespondError(w, 503, "restore_session_unavailable")
		return
	}
	token, err := current.IssueMiniApp(h.cfg.JWTUserSecret, user.ID, asserted.Family, asserted.AuthDate, now(), sessionTTL)
	if err != nil {
		httputil.RespondError(w, 503, "session_policy_unavailable")
		return
	}
	revoked, err := h.repo.SessionRevokedAt(r.Context(), token, "user", user.ID.String(), asserted.AuthDate, now())
	if err != nil || revoked {
		httputil.RespondError(w, 401, "session_unavailable")
		return
	}
	if _, err = h.restorePolicy(r.Context(), policy.Epoch); err != nil {
		httputil.RespondError(w, 503, "restore_session_unavailable")
		return
	}
	remaining := int(asserted.AuthDate.Add(sessionTTL).Sub(now()).Seconds())
	if remaining <= 0 {
		httputil.RespondError(w, 401, "session_expired")
		return
	}
	h.state.MarkActive(h.repo.DB(), asserted.ID)
	http.SetCookie(w, &http.Cookie{Name: "user_token", Value: token, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteNoneMode, MaxAge: remaining})
	httputil.RespondJSON(w, 200, map[string]any{"success": true, "user_id": user.ID.String()})
}
