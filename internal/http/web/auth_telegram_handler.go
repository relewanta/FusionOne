package web

import (
	"database/sql"
	"log/slog"
	"net/http"
	"time"

	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/httputil"
)

func (h *Handler) HandleTelegramMiniAppAuth(w http.ResponseWriter, r *http.Request) {
	if h.r1Sessions != nil {
		h.handleRestoreMiniApp(w, r)
		return
	}
	if r.Method != http.MethodPost {
		httputil.RespondError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		return
	}

	var req struct {
		InitData string `json:"initData"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, err.Error())
		return
	}

	if req.InitData == "" {
		httputil.RespondError(w, http.StatusBadRequest, "initData is required")
		return
	}

	now := time.Now
	if h.authNow != nil {
		now = h.authNow
	}
	// Resume uses an existing unrevoked cookie and the exact signed assertion
	// family. No new JWT/cookie is minted, even after the short exchange window.
	if cookie, e := r.Cookie("user_token"); e == nil {
		if claims, e := auth.ValidateUserJWTAt(cookie.Value, h.cfg.JWTUserSecret, now()); e == nil && claims.SessionFamily != "" {
			revoked, e := h.repo.SessionRevokedAt(r.Context(), cookie.Value, "user", claims.UserID.String(), claims.SessionIssuedAt(), now())
			if e != nil || revoked {
				httputil.RespondError(w, http.StatusUnauthorized, "Session unavailable")
				return
			}
			u, e := auth.ValidateTelegramAssertion(req.InitData, h.cfg.BotToken, now(), time.Duration(h.cfg.TelegramExchangeTTLSeconds)*time.Second, claims.SessionFamily)
			account, lookup := h.repo.User.GetByID(r.Context(), claims.UserID)
			if e == nil && lookup == nil && account != nil && account.TelegramID.Valid && account.TelegramID.Int64 == u.ID {
				httputil.RespondJSON(w, http.StatusOK, map[string]interface{}{"success": true, "user_id": claims.UserID.String()})
				return
			}
		}
	}
	tgUser, err := h.services.Auth.ValidateTelegramWebAppData(req.InitData, h.cfg.BotToken)
	if err != nil {
		slog.Warn("Telegram assertion rejected")
		httputil.RespondError(w, http.StatusUnauthorized, "Неверная подпись Telegram")
		return
	}

	ctx := r.Context()

	username := tgUser.Username
	if username == "" {
		username = tgUser.FirstName
	}

	// A revoked assertion must not rewrite profile/activity before rejection.
	existing, lookup := h.repo.User.GetByTelegramID(ctx, tgUser.ID)
	if lookup != nil && lookup != sql.ErrNoRows {
		httputil.RespondError(w, http.StatusServiceUnavailable, "Session unavailable")
		return
	}
	if existing != nil {
		priorToken, e := auth.GenerateMiniAppJWT(h.cfg.JWTUserSecret, existing.ID, tgUser.Family, tgUser.AuthDate, tgUser.AuthDate.Add(time.Duration(h.cfg.TelegramSessionTTLSeconds)*time.Second))
		if e != nil {
			httputil.RespondError(w, http.StatusServiceUnavailable, "Session policy unavailable")
			return
		}
		denied, e := h.repo.SessionRevokedAt(ctx, priorToken, "user", existing.ID.String(), tgUser.AuthDate, now())
		if e != nil || denied {
			httputil.RespondError(w, http.StatusUnauthorized, "Session unavailable")
			return
		}
	}
	u, err := h.repo.User.EnsureUserTelegram(ctx, tgUser.ID, username)
	if err != nil {
		slog.Error("EnsureUserTelegram failed in MiniApp Auth", "telegram_id", tgUser.ID, "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка инициализации профиля")
		return
	}

	token, err := auth.GenerateMiniAppJWT(h.cfg.JWTUserSecret, u.ID, tgUser.Family, tgUser.AuthDate, tgUser.AuthDate.Add(time.Duration(h.cfg.TelegramSessionTTLSeconds)*time.Second))
	if err != nil {
		slog.Error("Failed to generate JWT", "user_id", u.ID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка авторизации")
		return
	}

	revoked, sessionErr := h.repo.SessionRevokedAt(ctx, token, "user", u.ID.String(), tgUser.AuthDate, now())
	if sessionErr != nil || revoked {
		httputil.RespondError(w, http.StatusUnauthorized, "Session unavailable")
		return
	}
	remaining := int(tgUser.AuthDate.Add(time.Duration(h.cfg.TelegramSessionTTLSeconds) * time.Second).Sub(now()).Seconds())
	if remaining <= 0 {
		httputil.RespondError(w, http.StatusUnauthorized, "Session expired")
		return
	}
	h.state.MarkActive(h.repo.DB(), tgUser.ID)
	cookie := &http.Cookie{
		Name:     "user_token",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteNoneMode,
		MaxAge:   remaining,
	}
	http.SetCookie(w, cookie)

	httputil.RespondJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"user_id": u.ID.String(),
	})
}
