package admin

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/logger"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/recovery"
)

func (h *Handler) SetManagedLogs(logs *logger.ManagedLogs) { h.logs = logs }

func (h *Handler) logAccess(w http.ResponseWriter, r *http.Request, erase bool) (logger.LogAccess, bool) {
	c := middleware.GetAdminClaims(r.Context())
	if c == nil || !h.cfg.FullLogAccess(c.ID, c.Role, erase) {
		slog.Warn("Full log access denied", "log_class", "security", "reason", "explicit_permission_required")
		httputil.RespondError(w, 403, "Недостаточно прав для работы с журналами")
		return logger.LogAccess{}, false
	}
	// The route's RequireAdmin rechecks current DB membership and session.
	return logger.LogAccess{Admin: true, Read: !erase, Erase: erase, ActorID: strconv.Itoa(c.ID)}, true
}
func (h *Handler) HandleFullLogs(w http.ResponseWriter, r *http.Request) {
	a, ok := h.logAccess(w, r, false)
	if !ok {
		return
	}
	if h.logs == nil {
		httputil.RespondError(w, 503, "Хранилище журналов не подключено")
		return
	}
	rows, err := h.logs.Read(a, r.URL.Query().Get("class"))
	if err != nil {
		httputil.RespondError(w, 400, "Не удалось прочитать журнал")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httputil.RespondJSON(w, 200, map[string]any{"data": rows, "limit": 200})
}
func (h *Handler) HandleEraseLogs(w http.ResponseWriter, r *http.Request) {
	a, ok := h.logAccess(w, r, true)
	if !ok {
		return
	}
	if h.logs == nil {
		httputil.RespondError(w, 503, "Хранилище журналов не подключено")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	var command struct {
		Class     string `json:"class"`
		Operation string `json:"operation"`
		Confirm   string `json:"confirm"`
	}
	if err != nil || recovery.ValidateJSONStructure(raw) != nil {
		httputil.RespondError(w, 400, "Некорректная команда")
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&command) != nil || command.Confirm != "ERASE_CLASS" {
		httputil.RespondError(w, 400, "Требуется подтверждение очистки класса")
		return
	}
	n, err := h.logs.EarlyErase(a, command.Class, command.Operation)
	if err != nil {
		httputil.RespondError(w, 409, "Очистка не выполнена или требует проверки журнала")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httputil.RespondJSON(w, 200, map[string]any{"removed_segments": n})
}
