package web

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
)

func (h *Handler) HandleSendOTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || !strings.Contains(email, "@") {
		httputil.RespondError(w, http.StatusBadRequest, "Неверный email")
		return
	}

	ctx := r.Context()
	ip := httputil.GetRealIP(r)

	if !h.state.IncrementRateLimit("otp:ip:"+ip, 5, 5*time.Minute) ||
		!h.state.IncrementRateLimit("otp:email:"+email, 3, 5*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много запросов кода. Подождите пару минут.")
		return
	}

	if err := h.sendSessionOTP(ctx, email); err != nil {
		slog.Error("OTP delivery unavailable")
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка отправки кода на почту")
		return
	}

	httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (h *Handler) HandleVerifyOTP(w http.ResponseWriter, r *http.Request) {
	// SEC-17: Защита конечной точки проверки OTP от IP-based Brute Force атак
	ip := httputil.GetRealIP(r)
	if !h.state.IncrementRateLimit("verify_otp_ip:"+ip, 15, 5*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много попыток. Пожалуйста, подождите 5 минут.")
		return
	}

	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	code := strings.TrimSpace(req.Code)

	ok, verifiedEpoch, err := h.verifySessionOTP(r.Context(), email, code)
	if !ok || err != nil {
		msg := "Неверный или устаревший код"
		if err != nil {
			msg = err.Error()
		}
		httputil.RespondError(w, http.StatusUnauthorized, msg)
		return
	}

	if h.r1Sessions != nil {
		if _, err = h.restorePolicy(r.Context(), verifiedEpoch); err != nil {
			httputil.RespondError(w, 503, "restore_session_unavailable")
			return
		}
	}

	u, err := h.repo.User.EnsureUserEmail(r.Context(), email)
	if err != nil {
		slog.Error("Account initialization unavailable")
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка инициализации профиля пользователя. Пожалуйста, попробуйте еще раз.")
		return
	}

	token, err := h.issueUserSession(r.Context(), u.ID, email, verifiedEpoch)
	if err != nil {
		slog.Error("Failed to generate JWT", "user_id", u.ID.String(), "error", err)
		status := http.StatusInternalServerError
		if h.r1Sessions != nil {
			status = 503
		}
		httputil.RespondError(w, status, "Ошибка авторизации")
		return
	}

	cookie := &http.Cookie{
		Name:     "user_token",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   7 * 86400, // 7 дней
	}
	http.SetCookie(w, cookie)

	httputil.RespondJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
	})
}

func (h *Handler) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if current, e := r.Cookie("user_token"); e == nil {
		if claims, e := auth.ValidateUserJWT(current.Value, h.cfg.JWTUserSecret); e == nil && claims.ExpiresAt != nil {
			revoke := func() error {
				if h.r1Sessions != nil {
					if h.r1Revocations == nil {
						return auth.ErrRestoreSession
					}
					return h.r1Revocations.Logout(r.Context(), "user", current.Value)
				}
				return h.repo.RevokeSession(r.Context(), current.Value, claims.ExpiresAt.Time)
			}
			if err := revoke(); err != nil {
				httputil.RespondError(w, 503, "Не удалось завершить сеанс. Повторите попытку.")
				return
			}
		}
	}

	cookie := &http.Cookie{
		Name:     "user_token",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	}
	http.SetCookie(w, cookie)
	httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (h *Handler) HandleGenerateTelegramLink(w http.ResponseWriter, r *http.Request) {
	if h.r1Sessions != nil {
		h.handleRestoreTelegramLink(w, r)
		return
	}
	ip := httputil.GetRealIP(r)
	if !h.state.IncrementRateLimit("tg_link_req:"+ip, 5, 10*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много запросов. Попробуйте позже.")
		return
	}

	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	token, err := h.services.AccountLink.GenerateTelegramLinkToken(r.Context(), userID)
	if err != nil {
		slog.Error("Failed to generate telegram link token", "user_id", userID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка генерации ссылки")
		return
	}

	botName := h.getBotUsername()
	link := fmt.Sprintf("https://t.me/%s?start=%s", botName, token)
	httputil.RespondJSON(w, http.StatusOK, map[string]string{"link": link})
}
