package admin

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/service"
)

func (h *Handler) HandleOwnerMFARecoveryStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodPost {
		httputil.RespondError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		return
	}
	var req struct {
		Token    string `json:"token"`
		Login    string `json:"login"`
		Password string `json:"password"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 4096); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "Неверный запрос")
		return
	}
	ip := httputil.GetRealIP(r)
	if !h.state.IncrementRateLimitContext(r.Context(), "owner_mfa_recovery_start:"+ip, 5, 10*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много попыток. Запустите восстановление заново.")
		return
	}
	result, err := h.security.StartOwnerMFARecovery(r.Context(), h.repo, req.Token, strings.TrimSpace(req.Login), req.Password)
	if err != nil {
		if errors.Is(err, service.ErrOwnerMFARecovery) {
			httputil.RespondError(w, http.StatusUnauthorized, "Ссылка, логин или пароль неверны. Запустите восстановление заново при необходимости.")
			return
		}
		httputil.RespondError(w, http.StatusServiceUnavailable, "Не удалось начать восстановление. Запустите команду заново.")
		return
	}
	httputil.RespondJSON(w, http.StatusOK, result)
}

func (h *Handler) HandleOwnerMFARecoveryComplete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodPost {
		httputil.RespondError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		return
	}
	var req struct {
		StageToken string `json:"stage_token"`
		Code       string `json:"code"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1024); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "Неверный запрос")
		return
	}
	ip := httputil.GetRealIP(r)
	if !h.state.IncrementRateLimitContext(r.Context(), "owner_mfa_recovery_complete:"+ip, 10, 10*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много попыток. Запустите восстановление заново.")
		return
	}
	err := h.security.CompleteOwnerMFARecovery(r.Context(), h.repo, req.StageToken, req.Code)
	if err != nil {
		if errors.Is(err, service.ErrOwnerMFARecovery) || errors.Is(err, service.ErrSecondFactorEnrollment) {
			httputil.RespondError(w, http.StatusBadRequest, "Ссылка истекла или код не подтверждён. Запустите восстановление заново.")
			return
		}
		httputil.RespondError(w, http.StatusServiceUnavailable, "Не удалось завершить восстановление.")
		return
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true, "login_required": true})
}
