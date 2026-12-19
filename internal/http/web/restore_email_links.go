package web

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
)

func (h *Handler) restoreLinkPrincipal(w http.ResponseWriter, r *http.Request) (uuid.UUID, string, bool) {
	if h.r1Links == nil {
		httputil.RespondError(w, 503, "restore_link_unavailable")
		return uuid.Nil, "", false
	}
	policy, err := h.currentRestorePolicy(r.Context())
	if err != nil {
		httputil.RespondError(w, 503, "restore_session_unavailable")
		return uuid.Nil, "", false
	}
	cookie, err := r.Cookie("user_token")
	if err != nil {
		httputil.RespondError(w, 401, "session_unavailable")
		return uuid.Nil, "", false
	}
	claims, err := policy.ValidateUser(cookie.Value, h.cfg.JWTUserSecret, h.authNow())
	if err != nil {
		httputil.RespondError(w, 401, "session_unavailable")
		return uuid.Nil, "", false
	}
	id, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, 401, "session_unavailable")
		return uuid.Nil, "", false
	}
	return id, policy.Epoch, true
}
func (h *Handler) handleRestoreEmailSend(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, _, ok := h.restoreLinkPrincipal(w, r); !ok {
		return
	}
	var req struct {
		Email string `json:"email"`
	}
	if httputil.DecodeJSON(r, w, &req, 1<<20) != nil {
		httputil.RespondError(w, 400, "Неверный формат запроса")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || !strings.Contains(email, "@") {
		httputil.RespondError(w, 400, "Неверный email")
		return
	}
	if !h.state.IncrementRateLimit("link_email_ip:"+httputil.GetRealIP(r), 5, 5*time.Minute) || !h.state.IncrementRateLimit("link_email:"+email, 3, 5*time.Minute) {
		httputil.RespondError(w, 429, "Слишком много запросов кода. Подождите пару минут.")
		return
	}
	if h.r1OTP.Send(r.Context(), email) != nil {
		httputil.RespondError(w, 503, "Ошибка отправки кода на почту")
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
func (h *Handler) handleRestoreEmailVerify(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, epoch, ok := h.restoreLinkPrincipal(w, r)
	if !ok {
		return
	}
	if !h.state.IncrementRateLimit("link_email_verify_ip:"+httputil.GetRealIP(r), 15, 5*time.Minute) {
		httputil.RespondError(w, 429, "Слишком много попыток. Подождите 5 минут.")
		return
	}
	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if httputil.DecodeJSON(r, w, &req, 1<<20) != nil {
		httputil.RespondError(w, 400, "Неверный формат запроса")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	code := strings.TrimSpace(req.Code)
	verified, err := h.r1OTP.Verify(r.Context(), email, code)
	if _, stateErr := h.restorePolicy(r.Context(), epoch); stateErr != nil {
		httputil.RespondError(w, 503, "restore_session_unavailable")
		return
	}
	if err != nil || verified != epoch {
		httputil.RespondError(w, 400, "Неверный или устаревший код")
		return
	}
	message, err := h.r1Links.ProcessEmailLinkForEpoch(r.Context(), id, email, verified)
	if errors.Is(err, repository.ErrIdentityConflict) {
		httputil.RespondError(w, 409, "У аккаунтов уже есть разные способы входа. Обратитесь в поддержку: автоматическое объединение может привести к потере доступа.")
		return
	}
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось привязать email")
		return
	}
	httputil.RespondJSON(w, 200, map[string]any{"success": true, "message": message})
}
