package admin

import (
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"strings"
	"unicode/utf8"
)

func (h *Handler) HandleSupportNotes(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetAdminClaims(r.Context())
	if claims == nil {
		httputil.RespondError(w, 401, "Войдите заново")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == "POST" {
		var req struct {
			TicketID string `json:"ticket_id"`
			Text     string `json:"text"`
		}
		if httputil.DecodeJSON(r, w, &req, 20<<10) != nil || len(req.TicketID) > 128 || len(req.TicketID) == 0 {
			httputil.RespondError(w, 400, "Неверное обращение")
			return
		}
		req.Text = strings.TrimSpace(req.Text)
		if utf8.RuneCountInString(req.Text) == 0 || utf8.RuneCountInString(req.Text) > 4096 {
			httputil.RespondError(w, 400, "Заметка должна содержать от 1 до 4096 символов")
			return
		}
		if err := h.repo.AddSupportNote(r.Context(), req.TicketID, claims.ID, req.Text); err != nil {
			httputil.RespondError(w, 503, "Не удалось сохранить заметку")
			return
		}
		setAuditSubject(r, req.TicketID)
		httputil.RespondJSON(w, 201, map[string]bool{"success": true})
		return
	}
	id := r.URL.Query().Get("ticket_id")
	if len(id) == 0 || len(id) > 128 {
		httputil.RespondError(w, 400, "Неверное обращение")
		return
	}
	notes, err := h.repo.SupportNotes(r.Context(), id)
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить заметки")
		return
	}
	httputil.RespondJSON(w, 200, notes)
}
