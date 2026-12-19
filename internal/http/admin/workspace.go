package admin

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"log/slog"
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"strconv"
	"time"
)

func (h *Handler) HandleAdminMailings(w http.ResponseWriter, r *http.Request) {
	rows, err := h.repo.AdminMailings(r.Context())
	if err != nil {
		httputil.RespondError(w, 500, "Не удалось загрузить рассылки")
		return
	}
	httputil.RespondJSON(w, 200, rows)
}
func (h *Handler) HandleAdminAudit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, ok := h.logAccess(w, r, false); !ok {
		return
	}
	before := int64(0)
	if raw := r.URL.Query().Get("before"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			httputil.RespondError(w, 400, "Неверная страница журнала")
			return
		}
		before = value
	}
	rows, err := h.repo.AdminAudit(r.Context(), before)
	if err != nil {
		httputil.RespondError(w, 500, "Не удалось загрузить журнал действий")
		return
	}
	next := int64(0)
	if len(rows) > 50 {
		rows = rows[:50]
		next = rows[len(rows)-1].ID
	}
	httputil.RespondJSON(w, 200, map[string]any{"data": rows, "next_before": next})
}

type auditSubjectKey struct{}

func setAuditSubject(r *http.Request, value string) {
	if target, ok := r.Context().Value(auditSubjectKey{}).(*string); ok {
		*target = value
	}
}

type auditResponse struct {
	http.ResponseWriter
	status int
}

func (w *auditResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *auditResponse) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(body)
}
func (h *Handler) Audited(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		subject := r.PathValue("id")
		if subject == "" {
			subject = r.URL.Query().Get("id")
		}
		r = r.WithContext(context.WithValue(r.Context(), auditSubjectKey{}, &subject))
		recorder := &auditResponse{ResponseWriter: w}
		next(recorder, r)
		claims := middleware.GetAdminClaims(r.Context())
		if claims == nil {
			return
		}
		status := recorder.status
		if status == 0 {
			status = 200
		}
		// Never store request bodies, passwords, tokens, message text or attachments.
		event := repository.AdminAuditEvent{ActorID: claims.ID, ActorLogin: claims.Login, Method: r.Method, Path: r.URL.Path, SubjectID: subject, StatusCode: status}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
		defer cancel()
		if err := h.repo.WriteAdminAudit(ctx, event); err != nil {
			slog.Error("Admin audit write failed", "actor_id", claims.ID, "path", r.URL.Path, "status", status, "error", err)
		}
	}
}
func (h *Handler) enqueueAdminMailing(ctx context.Context, record *repository.AdminMailing) error {
	if record.Status != "pending" {
		return nil
	}
	if h.asynqClient == nil {
		return errors.New("mailing queue unavailable")
	}
	payload, _ := json.Marshal(map[string]int{"mailing_id": record.ID})
	_, err := h.asynqClient.EnqueueContext(ctx, asynq.NewTask("mailing:process", payload), asynq.TaskID("admin-mailing-"+strconv.Itoa(record.ID)), asynq.MaxRetry(10))
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}
func mailingKey(raw string) (uuid.UUID, error) {
	if raw == "" {
		return uuid.New(), nil
	}
	key, err := uuid.Parse(raw)
	if err != nil || key == uuid.Nil {
		return uuid.Nil, errors.New("invalid request id")
	}
	return key, nil
}
