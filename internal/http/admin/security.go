package admin

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

func (h *Handler) HandleSecurity(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetAdminClaims(r.Context())
	if claims == nil {
		httputil.RespondError(w, 401, "Войдите заново")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		snapshot, err := h.repo.StaffSecuritySnapshot(r.Context(), claims.ID)
		if err != nil {
			httputil.RespondError(w, 503, "Не удалось загрузить настройки")
			return
		}
		httputil.RespondJSON(w, 200, snapshot)
		return
	}
	var request struct {
		Action           string `json:"action"`
		Password         string `json:"password"`
		NewPassword      string `json:"new_password"`
		Code             string `json:"code"`
		ExpectedRevision string `json:"expected_revision"`
	}
	if err := httputil.DecodeJSON(r, w, &request, 4096); err != nil {
		httputil.RespondError(w, 400, "Неверный запрос")
		return
	}
	if !requireOwnerRevision(w, request.ExpectedRevision) {
		return
	}
	if !h.state.IncrementRateLimitContext(r.Context(), fmt.Sprintf("security:%d", claims.ID), 5, time.Minute) {
		httputil.RespondError(w, 429, "Слишком много попыток. Подождите минуту.")
		return
	}
	result, err := h.security.Apply(r.Context(), claims.ID, service.AdminSecurityCommand{Action: request.Action, Password: request.Password, NewPassword: request.NewPassword, Code: request.Code, ExpectedRevision: request.ExpectedRevision})
	if err != nil {
		h.respondSecurityError(w, r, err)
		return
	}
	setAuditSubject(r, request.Action+":"+strconv.Itoa(claims.ID))
	if request.Action == "enable_mfa" && claims.MFASetupOnly {
		http.SetCookie(w, &http.Cookie{Name: "admin_token", Value: "", Path: "/api/admin", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		http.SetCookie(w, &http.Cookie{Name: "admin_token", Value: "", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		w.Header().Set("Cache-Control", "no-store")
		httputil.RespondJSON(w, 200, map[string]bool{"success": true, "mfa_setup_complete": true})
		return
	}
	if result != nil {
		httputil.RespondJSON(w, 200, result)
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}

// Only transport adapters translate application failures into status codes.
// Unexpected errors never expose storage queries or encryption material.
func (h *Handler) respondSecurityError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, actor.ErrForbidden):
		httputil.RespondError(w, 403, "Доступ отозван; войдите заново")
	case errors.Is(err, repository.ErrOwnerOperationConflict):
		httputil.RespondError(w, 409, "Настройки изменились. Обновите страницу перед повтором.")
	case errors.Is(err, service.ErrSecondFactorRequired), errors.Is(err, service.ErrSecondFactorReused):
		status := http.StatusUnauthorized
		if middleware.GetAdminClaims(r.Context()) != nil {
			status = http.StatusForbidden
		}
		httputil.RespondError(w, status, err.Error())
	case errors.Is(err, service.ErrCurrentPassword):
		httputil.RespondError(w, http.StatusForbidden, service.ErrCurrentPassword.Error())
	case errors.Is(err, service.ErrSecondFactorEnabled):
		httputil.RespondError(w, http.StatusConflict, service.ErrSecondFactorEnabled.Error())
	case errors.Is(err, service.ErrSecondFactorEnrollment), errors.Is(err, service.ErrNewPassword), errors.Is(err, service.ErrSecurityAction):
		httputil.RespondError(w, http.StatusBadRequest, err.Error())
	default:
		httputil.RespondError(w, http.StatusServiceUnavailable, "Изменение не сохранено. Повторите попытку.")
	}
}
