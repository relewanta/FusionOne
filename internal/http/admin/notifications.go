package admin

import (
	"errors"
	"fmt"
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
	"sort"
	"strconv"
)

func (h *Handler) HandleNotifications(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	status, kind := r.URL.Query().Get("status"), r.URL.Query().Get("kind")
	if status != "" && status != "sent" && status != "pending" && status != "cancelled" && status != "failed" || len(kind) > 64 {
		httputil.RespondError(w, 400, "Неверный фильтр")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	if page > 200 {
		httputil.RespondError(w, 400, "Слишком большая страница")
		return
	}
	scenarios, err := h.repo.NotificationScenarios(r.Context())
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить сценарии")
		return
	}
	revision, err := h.repo.OwnerNotificationsRevision(r.Context(), scenarios)
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить revision сценариев")
		return
	}
	history, err := h.repo.NotificationHistory(r.Context(), status, kind, page)
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить историю")
		return
	}
	metrics, err := h.repo.NotificationMetrics(r.Context())
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить показатели")
		return
	}
	hasMore := len(history) > 50
	if hasMore {
		history = history[:50]
	}
	httputil.RespondJSON(w, 200, map[string]any{"revision": revision, "scenarios": scenarios, "history": history, "metrics": metrics, "has_more": hasMore, "page": page})
}
func (h *Handler) HandleNotificationScenarios(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scenarios        []repository.NotificationScenario `json:"scenarios"`
		ExpectedRevision string                            `json:"expected_revision"`
	}
	if httputil.DecodeJSON(r, w, &req, 65536) != nil || len(req.Scenarios) == 0 || len(req.Scenarios) > 20 {
		httputil.RespondError(w, 400, "Проверьте сценарии")
		return
	}
	if !requireOwnerRevision(w, req.ExpectedRevision) {
		return
	}
	err := h.repo.WithTx(r.Context(), func(repo *repository.Repository) error {
		if err := repo.LockOwnerNotifications(r.Context()); err != nil {
			return err
		}
		current, err := repo.NotificationScenarios(r.Context())
		if err != nil {
			return err
		}
		before, err := repo.OwnerNotificationsRevision(r.Context(), current)
		if err != nil {
			return err
		}
		if before != req.ExpectedRevision {
			return repository.ErrNotificationConflict
		}
		known := map[string]repository.NotificationScenario{}
		for _, s := range current {
			known[s.ID] = s
		}
		if len(current) != len(req.Scenarios) {
			return fmt.Errorf("передайте все сценарии")
		}
		seen := map[string]bool{}
		sort.Slice(req.Scenarios, func(i, j int) bool { return req.Scenarios[i].ID < req.Scenarios[j].ID })
		for _, s := range req.Scenarios {
			if _, ok := known[s.ID]; !ok || seen[s.ID] {
				return fmt.Errorf("неизвестный или повторяющийся сценарий")
			}
			seen[s.ID] = true
			if err = s.Validate(); err != nil {
				return err
			}
			known[s.ID] = s
		}
		if known["expiry_72h"].Hours <= known["expiry_24h"].Hours || known["expiry_24h"].Hours <= known["expiry_3h"].Hours || known["expiry_3h"].Hours < 1 || known["expiry_72h"].Hours > 168 || known["trial_3h"].Hours < 1 || known["trial_3h"].Hours > 24 || known["winback"].Hours < 24 || known["setup_help"].Hours < 1 {
			return fmt.Errorf("проверьте порядок напоминаний: первое раньше второго и третьего; возврат — не раньше суток")
		}
		for _, s := range req.Scenarios {
			if err = repo.SaveNotificationScenario(r.Context(), s); err != nil {
				return err
			}
		}
		saved, err := repo.NotificationScenarios(r.Context())
		if err != nil {
			return err
		}
		after, err := repo.OwnerNotificationsRevision(r.Context(), saved)
		if err != nil {
			return err
		}
		fields := map[string]bool{}
		old := map[string]repository.NotificationScenario{}
		for _, s := range current {
			old[s.ID] = s
		}
		for _, s := range saved {
			for _, field := range ownerChangedFields(old[s.ID], s, "enabled", "hours", "body", "button", "action") {
				fields[field] = true
			}
		}
		changed := []string{}
		for field := range fields {
			changed = append(changed, field)
		}
		sort.Strings(changed)
		return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "notification_settings", SubjectID: "singleton", Action: "update", BeforeRevision: before, AfterRevision: after, ChangedFields: changed})
	})
	if ownerMutationDenied(w, err) {
		return
	}
	if err != nil {
		if errors.Is(err, repository.ErrNotificationConflict) {
			httputil.RespondError(w, 409, err.Error())
		} else if message := safeNotificationError(err); message != "" {
			httputil.RespondError(w, 400, "Не удалось сохранить: "+message)
		} else {
			httputil.RespondError(w, 500, "Не удалось сохранить сценарии. Изменения отменены.")
		}
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
func safeNotificationError(err error) string {
	// Validation is safe to display; database errors must not disclose internals.
	switch err.Error() {
	case "передайте все сценарии", "неизвестный или повторяющийся сценарий", "проверьте текст, кнопку и время отправки", "неизвестный экран кнопки", "доступны только {date}, {time}, {remaining_gb}", "проверьте порядок напоминаний: первое раньше второго и третьего; возврат — не раньше суток":
		return err.Error()
	}
	return ""
}
