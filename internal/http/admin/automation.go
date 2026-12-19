package admin

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
	"strconv"
)

type adminRuleRecord struct {
	repository.AutomationRule
	Revision string `json:"revision"`
}

func ruleRecord(rule repository.AutomationRule) adminRuleRecord {
	raw, _ := json.Marshal(rule)
	sum := sha256.Sum256(raw)
	return adminRuleRecord{rule, hex.EncodeToString(sum[:])}
}
func (h *Handler) HandleWebAdminAutomations(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		rules, err := h.repo.Automation.ListAll(r.Context())
		if err != nil {
			httputil.RespondError(w, 500, "Не удалось загрузить правила")
			return
		}
		out := make([]adminRuleRecord, 0, len(rules))
		for _, rule := range rules {
			record := ruleRecord(rule)
			record.Revision, err = h.repo.OwnerRecordRevision(r.Context(), "automation", strconv.Itoa(rule.ID), record.Revision)
			if err != nil {
				httputil.RespondError(w, 503, "Не удалось загрузить revision")
				return
			}
			out = append(out, record)
		}
		httputil.RespondJSON(w, 200, out)
	case http.MethodPost:
		var rule repository.AutomationRule
		if err := httputil.DecodeJSON(r, w, &rule, 16384); err != nil {
			httputil.RespondError(w, 400, "Неверный формат правила")
			return
		}
		if err := validateAutomation(&rule); err != nil {
			httputil.RespondError(w, 400, err.Error())
			return
		}
		record := ruleRecord(rule)
		if err := h.repo.WithTx(r.Context(), func(repo *repository.Repository) error {
			if err := repo.Automation.Create(r.Context(), &rule); err != nil {
				return err
			}
			var err error
			record = ruleRecord(rule)
			record.Revision, err = repo.OwnerRecordRevision(r.Context(), "automation", strconv.Itoa(rule.ID), record.Revision)
			if err != nil {
				return err
			}
			return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "automation", SubjectID: strconv.Itoa(rule.ID), Action: "create", AfterRevision: record.Revision, ChangedFields: ownerChangedFields(nil, rule, "name", "condition_type", "condition_value", "action_type", "action_value", "notification_text", "is_active")})
		}); err != nil {
			httputil.RespondError(w, 500, "Не удалось создать правило")
			return
		}
		httputil.RespondJSON(w, 200, record)
	default:
		httputil.RespondError(w, 405, "Метод не поддерживается")
	}
}
func (h *Handler) HandleWebAdminAutomationItem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		httputil.RespondError(w, 400, "Неверный ID правила")
		return
	}
	if r.Method != http.MethodPut && r.Method != http.MethodDelete {
		httputil.RespondError(w, 405, "Метод не поддерживается")
		return
	}
	var req struct {
		repository.AutomationRule
		ExpectedRevision string `json:"expected_revision"`
	}
	if r.Method == http.MethodPut {
		if err := httputil.DecodeJSON(r, w, &req, 16384); err != nil {
			httputil.RespondError(w, 400, "Неверный формат правила")
			return
		}
		req.ID = id
		if err := validateAutomation(&req.AutomationRule); err != nil {
			httputil.RespondError(w, 400, err.Error())
			return
		}
	}
	revision := req.ExpectedRevision
	if r.Method == http.MethodDelete {
		revision = deleteOwnerRevision(r)
	}
	if !requireOwnerRevision(w, revision) {
		return
	}

	record := ruleRecord(req.AutomationRule)
	err = h.repo.WithTx(r.Context(), func(repo *repository.Repository) error {
		current, err := repo.AutomationForUpdate(r.Context(), id)
		if err != nil {
			return err
		}
		before, err := repo.OwnerRecordRevision(r.Context(), "automation", strconv.Itoa(id), ruleRecord(*current).Revision)
		if err != nil {
			return err
		}
		if revision != before {
			return errTariffConflict
		}
		if r.Method == http.MethodDelete {
			if err := repo.Automation.Delete(r.Context(), id); err != nil {
				return err
			}
			return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "automation", SubjectID: strconv.Itoa(id), Action: "delete", BeforeRevision: before})
		}
		if err := repo.Automation.Update(r.Context(), &req.AutomationRule); err != nil {
			return err
		}
		record = ruleRecord(req.AutomationRule)
		record.Revision, err = repo.OwnerRecordRevision(r.Context(), "automation", strconv.Itoa(id), record.Revision)
		if err != nil {
			return err
		}
		return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "automation", SubjectID: strconv.Itoa(id), Action: "update", BeforeRevision: before, AfterRevision: record.Revision, ChangedFields: ownerChangedFields(*current, req.AutomationRule, "name", "condition_type", "condition_value", "action_type", "action_value", "notification_text", "is_active")})
	})
	if errors.Is(err, sql.ErrNoRows) {
		httputil.RespondError(w, 404, "Правило не найдено")
		return
	}
	if ownerMutationDenied(w, err) {
		return
	}
	if errors.Is(err, errTariffConflict) {
		httputil.RespondError(w, 409, "Правило изменилось в другой вкладке. Обновите список.")
		return
	}
	if err != nil {
		httputil.RespondError(w, 500, "Не удалось сохранить правило")
		return
	}
	if r.Method == http.MethodDelete {
		httputil.RespondJSON(w, 200, map[string]bool{"success": true})
		return
	}
	httputil.RespondJSON(w, 200, record)
}
