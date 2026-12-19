package web

import (
	"errors"
	"github.com/google/uuid"
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
)

func (h *Handler) HandleNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	id, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Войдите в аккаунт")
		return
	}
	if r.Method == http.MethodPut {
		var p repository.NotificationPreferences
		if httputil.DecodeJSON(r, w, &p, 4096) != nil {
			httputil.RespondError(w, 400, "Проверьте настройки уведомлений")
			return
		}
		if err = p.Validate(); err != nil {
			httputil.RespondError(w, 400, err.Error())
			return
		}
		if err = h.repo.SaveNotificationPreferences(r.Context(), id, p); err != nil {
			if errors.Is(err, repository.ErrNotificationConflict) {
				httputil.RespondError(w, 409, err.Error())
			} else {
				httputil.RespondError(w, 503, "Не удалось сохранить уведомления")
			}
			return
		}
	}
	p, err := h.repo.NotificationPreferences(r.Context(), id)
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить уведомления")
		return
	}
	httputil.RespondJSON(w, 200, p)
}
func (h *Handler) HandleNotificationClick(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	id, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Войдите в аккаунт")
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if httputil.DecodeJSON(r, w, &req, 512) != nil {
		httputil.RespondError(w, 400, "Неверный переход")
		return
	}
	token, err := uuid.Parse(req.Token)
	if err != nil {
		httputil.RespondError(w, 400, "Неверный переход")
		return
	}
	if err = h.repo.RecordNotificationClick(r.Context(), id, token); err != nil {
		httputil.RespondError(w, 503, "Не удалось сохранить переход")
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}

func (h *Handler) HandleNotificationTimezone(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	id, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Войдите в аккаунт")
		return
	}
	var req struct {
		Timezone string `json:"timezone"`
	}
	if httputil.DecodeJSON(r, w, &req, 256) != nil {
		httputil.RespondError(w, 400, "Неверный часовой пояс")
		return
	}
	p := repository.DefaultNotificationPreferences()
	p.Timezone = req.Timezone
	if err = p.Validate(); err != nil {
		httputil.RespondError(w, 400, "Неверный часовой пояс")
		return
	}
	if err = h.repo.SyncNotificationTimezone(r.Context(), id, req.Timezone); err != nil {
		httputil.RespondError(w, 503, "Не удалось обновить часовой пояс")
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
