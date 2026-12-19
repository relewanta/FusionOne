package admin

import (
	"database/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"log/slog"
	"net/http"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/http/supportupload"
	"strconv"
	"strings"
	"unicode/utf8"

	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/supportbudget"
)

func (h *Handler) HandleWebAdminSupportTickets(w http.ResponseWriter, r *http.Request) {
	st, loadErr := repository.LoadSettings(r.Context(), h.repo.Settings, h.cfg)
	if loadErr != nil {
		httputil.RespondError(w, 503, "Настройки поддержки временно недоступны")
		return
	}
	if st.SupportChannel == "telegram" {
		httputil.RespondError(w, http.StatusForbidden, "Поддержка работает только через Telegram")
		return
	}

	status := r.URL.Query().Get("status")
	if status != "" && status != "open" && status != "closed" && status != "all" {
		httputil.RespondError(w, 400, "Неверный статус обращения")
		return
	}
	adminID := 0
	if claims := middleware.GetAdminClaims(r.Context()); claims != nil {
		adminID = claims.ID
	}
	if r.URL.Query().Get("summary") == "true" {
		open, unread, err := h.repo.SupportQueueCounters(r.Context(), adminID)
		if err != nil {
			httputil.RespondError(w, 503, "Не удалось проверить обращения")
			return
		}
		w.Header().Set("X-Support-Open", strconv.Itoa(open))
		w.Header().Set("X-Support-Total", strconv.Itoa(open))
		w.Header().Set("X-Support-Unread", strconv.Itoa(unread))
		httputil.RespondJSON(w, 200, []repository.Ticket{})
		return
	}
	offset, parseErr := strconv.Atoi(r.URL.Query().Get("offset"))
	if r.URL.Query().Get("offset") != "" && (parseErr != nil || offset < 0 || offset > 1000000) {
		httputil.RespondError(w, 400, "Неверная страница")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(query) > 200 {
		httputil.RespondError(w, 400, "Поисковый запрос слишком длинный")
		return
	}
	page, err := h.repo.SupportQueue(r.Context(), status, adminID, query, r.URL.Query().Get("waiting") == "true", offset)
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить обращения")
		return
	}
	tickets := page.Tickets
	w.Header().Set("X-Support-Total", strconv.Itoa(page.Total))
	w.Header().Set("X-Support-Open", strconv.Itoa(page.OpenCount))
	w.Header().Set("X-Support-Unread", strconv.Itoa(page.UnreadCount))
	if err != nil {
		slog.Error("ListAllWithDetails failed", "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка загрузки списка обращений")
		return
	}
	if tickets == nil {
		tickets = []repository.Ticket{}
	}
	httputil.RespondJSON(w, http.StatusOK, tickets)
}

func (h *Handler) HandleWebAdminSupportMessages(w http.ResponseWriter, r *http.Request) {
	st, loadErr := repository.LoadSettings(r.Context(), h.repo.Settings, h.cfg)
	if loadErr != nil {
		httputil.RespondError(w, 503, "Настройки поддержки временно недоступны")
		return
	}
	if st.SupportChannel == "telegram" {
		httputil.RespondError(w, http.StatusForbidden, "Поддержка работает только через Telegram")
		return
	}

	ticketID := r.URL.Query().Get("ticket_id")
	if ticketID == "" {
		httputil.RespondError(w, http.StatusBadRequest, "ticket_id is required")
		return
	}
	before, parseErr := strconv.Atoi(r.URL.Query().Get("before_id"))
	if r.URL.Query().Get("before_id") != "" && (parseErr != nil || before < 1) {
		httputil.RespondError(w, 400, "Неверный курсор сообщений")
		return
	}
	msgs, more, err := h.repo.SupportMessagesPage(r.Context(), nil, ticketID, before)
	w.Header().Set("X-Support-Has-More", strconv.FormatBool(more))
	if err != nil {
		slog.Error("GetTicketMessages failed", "ticket_id", ticketID, "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка загрузки сообщений")
		return
	}
	if msgs == nil {
		msgs = []repository.TicketMessage{}
	}
	for i := range msgs {
		if msgs[i].MediaFileID != "" && !strings.HasPrefix(msgs[i].MediaFileID, "http") {
			msgs[i].MediaFileID = "/api/files/" + msgs[i].MediaFileID
		}
	}
	httputil.RespondJSON(w, http.StatusOK, msgs)
}

func (h *Handler) HandleWebAdminSupportReply(w http.ResponseWriter, r *http.Request) {
	st, loadErr := repository.LoadSettings(r.Context(), h.repo.Settings, h.cfg)
	if loadErr != nil {
		httputil.RespondError(w, 503, "Настройки поддержки временно недоступны")
		return
	}
	if st.SupportChannel == "telegram" {
		httputil.RespondError(w, http.StatusForbidden, "Поддержка работает только через Telegram")
		return
	}

	var req service.ReplyRequest
	ctx := r.Context()
	claims := middleware.GetAdminClaims(ctx)

	req.RequestID = r.Header.Get("Idempotency-Key")
	if req.RequestID != "" {
		if _, err := uuid.Parse(req.RequestID); err != nil {
			httputil.RespondError(w, 400, "Неверный ключ отправки")
			return
		}
	}
	req.AdminName = "Оператор"
	if claims != nil {
		req.AdminID = claims.ID
		if claims.Login != "" {
			req.AdminName = claims.Login
		}
	}

	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		release, ok := middleware.AcquireSupportUploadContext(w, r)
		if !ok {
			return
		}
		defer release()
		r.Body = http.MaxBytesReader(w, r.Body, service.SupportMultipartLimit)
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			httputil.RespondError(w, http.StatusBadRequest, "Ошибка чтения файла. Видео — до 100 МБ, остальные файлы — до 20 МБ")
			return
		}
		defer r.MultipartForm.RemoveAll()
		req.TicketID = r.FormValue("ticket_id")
		req.Text = strings.TrimSpace(r.FormValue("text"))

		file, header, errFile := r.FormFile("file")
		if errFile == nil && file != nil {
			defer file.Close()
			req.FileName = header.Filename

			fileBytes, kind, releaseMemory, ok := supportupload.Read(w, r, file, header)
			if !ok {
				return
			}
			defer releaseMemory()
			req.FileBytes, req.ContentType = fileBytes, kind
		}
	} else {
		var jsonReq struct {
			TicketID string `json:"ticket_id"`
			Text     string `json:"text"`
		}
		if err := httputil.DecodeJSON(r, w, &jsonReq, 1<<20); err != nil {
			httputil.RespondError(w, http.StatusBadRequest, "Неверный формат запроса")
			return
		}
		req.TicketID = jsonReq.TicketID
		req.Text = strings.TrimSpace(jsonReq.Text)
	}

	if req.TicketID == "" || len(req.TicketID) > 100 || utf8.RuneCountInString(req.Text) > 4096 || (req.Text == "" && len(req.FileBytes) == 0) {
		httputil.RespondError(w, 400, "Укажите обращение, сообщение до 4096 символов или вложение")
		return
	}
	if err := service.ValidateSupportMessage(req.Text, req.FileBytes, req.ContentType); err != nil {
		httputil.RespondError(w, 400, err.Error())
		return
	}
	ctx = r.Context()
	if err := h.services.Support.ReplyToTicket(ctx, req); err != nil {
		if errors.Is(err, repository.ErrSupportUploadQuota) || errors.Is(err, repository.ErrSupportRate) || errors.Is(err, supportbudget.ErrBusy) {
			w.Header().Set("Retry-After", "5")
			httputil.RespondError(w, 429, "Достигнут лимит вложений. Повторите позже.")
			return
		}
		if errors.Is(err, actor.ErrForbidden) {
			httputil.RespondError(w, http.StatusForbidden, "Доступ запрещен")
			return
		}
		slog.Error("ReplyToTicket failed", "ticket_id", req.TicketID, "error", err)
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "не найден") || strings.Contains(err.Error(), "закрыто") || strings.Contains(err.Error(), "заполните") {
			status = http.StatusBadRequest
			httputil.RespondError(w, status, err.Error())
			return
		}
		httputil.RespondError(w, status, "Внутренняя ошибка при отправке ответа")
		return
	}

	httputil.RespondJSON(w, http.StatusOK, map[string]any{
		"success":    true,
		"attachment": h.repo.SupportAttachmentSummary(ctx, "admin", fmt.Sprint(req.AdminID), req.RequestID, int64(len(req.FileBytes))),
		"message":    h.repo.SupportMessageForRequest(ctx, "admin", fmt.Sprint(req.AdminID), req.RequestID),
	})
}

func (h *Handler) HandleWebAdminSupportClose(w http.ResponseWriter, r *http.Request) {
	st, loadErr := repository.LoadSettings(r.Context(), h.repo.Settings, h.cfg)
	if loadErr != nil {
		httputil.RespondError(w, 503, "Настройки поддержки временно недоступны")
		return
	}
	if st.SupportChannel == "telegram" {
		httputil.RespondError(w, http.StatusForbidden, "Поддержка работает только через Telegram")
		return
	}

	var req struct {
		TicketID string `json:"ticket_id"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil || req.TicketID == "" {
		httputil.RespondError(w, http.StatusBadRequest, "ticket_id is required")
		return
	}

	if err := h.services.Support.CloseTicket(r.Context(), req.TicketID); err != nil {
		if errors.Is(err, actor.ErrForbidden) {
			httputil.RespondError(w, http.StatusForbidden, "Доступ запрещен")
			return
		}
		slog.Error("CloseTicket failed", "ticket_id", req.TicketID, "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка при закрытии обращения")
		return
	}

	httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (h *Handler) HandleWebAdminSupportTemplates(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		list, err := h.repo.Ticket.ListTemplates(r.Context())
		if err != nil {
			slog.Error("ListTemplates failed", "error", err)
			httputil.RespondError(w, http.StatusInternalServerError, "Ошибка загрузки шаблонов")
			return
		}
		if list == nil {
			list = []repository.SupportTemplate{}
		}
		type templateRecord struct {
			repository.SupportTemplate
			Revision string `json:"revision"`
		}
		records := make([]templateRecord, 0, len(list))
		for _, p := range list {
			revision, err := h.repo.OwnerTemplateRevision(r.Context(), p)
			if err != nil {
				httputil.RespondError(w, 503, "Не удалось загрузить revision шаблона")
				return
			}
			records = append(records, templateRecord{p, revision})
		}
		httputil.RespondJSON(w, http.StatusOK, records)
		return
	}

	if r.Method == http.MethodPost {
		var req struct {
			Title string `json:"title"`
			Text  string `json:"text"`
		}
		if err := httputil.DecodeJSON(r, w, &req, 32768); err != nil || strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Text) == "" || utf8.RuneCountInString(req.Title) > 100 || utf8.RuneCountInString(req.Text) > 4096 {
			httputil.RespondError(w, http.StatusBadRequest, "Заполните все поля")
			return
		}
		_, err := h.repo.CreateOwnerTemplate(r.Context(), req.Title, req.Text)
		if ownerMutationDenied(w, err) {
			return
		}
		if err != nil {
			slog.Error("CreateTemplate failed", "error", err)
			httputil.RespondError(w, http.StatusInternalServerError, "Ошибка создания шаблона")
			return
		}
		httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
		return
	}

	if r.Method == http.MethodDelete {
		idStr := r.URL.Query().Get("id")
		id, err := strconv.Atoi(idStr)
		if err != nil || id <= 0 {
			httputil.RespondError(w, 400, "Неверный ID шаблона")
			return
		}
		revision := deleteOwnerRevision(r)
		if !requireOwnerRevision(w, revision) {
			return
		}
		err = h.repo.WithTx(r.Context(), func(repo *repository.Repository) error {
			current, err := repo.OwnerTemplateForUpdate(r.Context(), id)
			if err != nil {
				return err
			}
			before, err := repo.OwnerTemplateRevision(r.Context(), *current)
			if err != nil {
				return err
			}
			if revision != before {
				return errTariffConflict
			}
			if err = repo.Ticket.DeleteTemplate(r.Context(), id); err != nil {
				return err
			}
			return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "support_template", SubjectID: strconv.Itoa(id), Action: "delete", BeforeRevision: before})
		})
		if ownerMutationDenied(w, err) {
			return
		}
		if errors.Is(err, errTariffConflict) {
			httputil.RespondError(w, 409, "Шаблон изменился; обновите список")
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			httputil.RespondError(w, 404, "Шаблон не найден")
			return
		}
		if err != nil {
			httputil.RespondError(w, 500, "Ошибка удаления шаблона")
			return
		}
		httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
		return
	}
}

func (h *Handler) HandleWebAdminSupportRead(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetAdminClaims(r.Context())
	if claims == nil {
		httputil.RespondError(w, 401, "Нужна авторизация")
		return
	}
	var req struct {
		TicketID string `json:"ticket_id"`
		Through  int    `json:"through_id"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 2048); err != nil || req.TicketID == "" || len(req.TicketID) > 100 || req.Through < 1 {
		httputil.RespondError(w, 400, "Неверный курсор сообщений")
		return
	}
	if err := h.repo.ReadAdminSupport(r.Context(), req.TicketID, claims.ID, req.Through); err != nil {
		httputil.RespondError(w, 500, "Не удалось отметить сообщения прочитанными")
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}

func (h *Handler) HandleSupportClaim(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetAdminClaims(r.Context())
	if claims == nil {
		httputil.RespondError(w, 401, "Войдите заново")
		return
	}
	var req struct {
		TicketID string `json:"ticket_id"`
		Release  bool   `json:"release"`
	}
	if httputil.DecodeJSON(r, w, &req, 1024) != nil || len(req.TicketID) > 128 {
		httputil.RespondError(w, 400, "Неверное обращение")
		return
	}
	assigned, err := h.repo.AssignSupportTicket(r.Context(), req.TicketID, claims.ID, req.Release, claims.Role == "admin")
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось изменить ответственного")
		return
	}
	if !assigned {
		httputil.RespondError(w, 409, "Обращение уже взял другой сотрудник либо оно закрыто. Обновите список.")
		return
	}
	setAuditSubject(r, req.TicketID)
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
