package r1profile

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/httputil"
)

type canonicalAutomationDTO struct {
	ID               int64  `json:"id"`
	Revision         int64  `json:"revision"`
	Name             string `json:"name"`
	ConditionType    string `json:"condition_type"`
	ConditionValue   int64  `json:"condition_value"`
	ActionType       string `json:"action_type"`
	ActionValue      int64  `json:"action_value"`
	DailyLimitDays   int64  `json:"daily_limit_days"`
	AccountLimitDays int64  `json:"account_limit_days"`
	NotificationText string `json:"notification_text"`
	IsActive         bool   `json:"is_active"`
	ExpectedRevision int64  `json:"expected_revision,omitempty"`
}

func (s *CanonicalIngress) automations(w http.ResponseWriter, r *http.Request) {
	db := s.security.DB()
	if r.Method == http.MethodGet {
		rows, err := db.QueryContext(r.Context(), `SELECT id,revision,name,inactivity_days,days,daily_limit_days,account_limit_days,notification,active FROM benefit_rules ORDER BY id`)
		if err != nil {
			unavailable(w)
			return
		}
		defer rows.Close()
		out := make([]canonicalAutomationDTO, 0)
		for rows.Next() {
			var d canonicalAutomationDTO
			if err = rows.Scan(&d.ID, &d.Revision, &d.Name, &d.ConditionValue, &d.ActionValue, &d.DailyLimitDays, &d.AccountLimitDays, &d.NotificationText, &d.IsActive); err != nil {
				unavailable(w)
				return
			}
			d.ConditionType, d.ActionType = "inactivity_days", "add_days"
			out = append(out, d)
		}
		if rows.Err() != nil {
			unavailable(w)
			return
		}
		httputil.RespondJSON(w, http.StatusOK, out)
		return
	}
	var req canonicalAutomationDTO
	if r.Method == http.MethodPost {
		if err := decodeAutomation(w, r, &req); err != nil {
			httputil.RespondError(w, 400, "invalid_automation")
			return
		}
		var err error
		err = db.QueryRowContext(r.Context(), `SELECT nextval('benefit_rule_id_seq')`).Scan(&req.ID)
		if err != nil {
			unavailable(w)
			return
		}
	} else if r.Method == http.MethodPut {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			httputil.RespondError(w, 400, "invalid_automation_id")
			return
		}
		if err = decodeAutomation(w, r, &req); err != nil {
			httputil.RespondError(w, 400, "invalid_automation")
			return
		}
		req.ID = id
		if req.ExpectedRevision <= 0 {
			httputil.RespondError(w, 400, "invalid_automation_revision")
			return
		}
	} else if r.Method == http.MethodDelete {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		revision, revErr := strconv.ParseInt(strings.Trim(r.Header.Get("If-Match"), `"`), 10, 64)
		if err != nil || id <= 0 || revErr != nil || revision <= 0 {
			httputil.RespondError(w, 400, "invalid_automation_revision")
			return
		}
		if err = db.QueryRowContext(r.Context(), `SELECT id,revision,name,inactivity_days,days,daily_limit_days,account_limit_days,notification,active FROM benefit_rules WHERE id=$1`, id).Scan(&req.ID, &req.Revision, &req.Name, &req.ConditionValue, &req.ActionValue, &req.DailyLimitDays, &req.AccountLimitDays, &req.NotificationText, &req.IsActive); err != nil {
			automationWriteError(w, err)
			return
		}
		req.ExpectedRevision = revision
		req.IsActive = false
	} else {
		httputil.RespondError(w, 405, "method_not_allowed")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len([]rune(req.Name)) > 100 || req.ConditionValue < 0 || req.ConditionValue > 3650 || req.ActionValue < 1 || req.ActionValue > 3650 || req.DailyLimitDays < 0 || req.DailyLimitDays > 365000 || req.AccountLimitDays < 0 || req.AccountLimitDays > 3650 || len([]rune(req.NotificationText)) > 4096 || (req.IsActive && (req.DailyLimitDays < req.ActionValue || req.AccountLimitDays < req.ActionValue)) {
		httputil.RespondError(w, 400, "invalid_automation")
		return
	}
	if req.ConditionType != "" && req.ConditionType != "inactivity_days" || req.ActionType != "" && req.ActionType != "add_days" {
		httputil.RespondError(w, 400, "unsupported_automation")
		return
	}
	if req.ExpectedRevision == 0 {
		req.ExpectedRevision = req.Revision
	}
	runtime, err := v1candidate.NewBenefitRuntime(s.allocator, canonicalPaidConsentAuthority{}, "canonical-benefit-admin", time.Second)
	if err != nil {
		automationWriteError(w, err)
		return
	}
	err = runtime.ConfigureRule(r.Context(), uuid.NewString(), "admin_automation", v1candidate.BenefitRule{ID: req.ID, ExpectedRevision: req.ExpectedRevision, Name: strings.TrimSpace(req.Name), InactivityDays: req.ConditionValue, Days: req.ActionValue, DailyLimitDays: req.DailyLimitDays, AccountLimitDays: req.AccountLimitDays, Notification: req.NotificationText, Active: req.IsActive})
	if err != nil {
		automationWriteError(w, err)
		return
	}
	req.ConditionType = "inactivity_days"
	req.ActionType = "add_days"
	req.Revision = req.ExpectedRevision + 1
	req.ExpectedRevision = 0
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	httputil.RespondJSON(w, http.StatusOK, req)
}

func decodeAutomation(w http.ResponseWriter, r *http.Request, out *canonicalAutomationDTO) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("trailing_json")
	}
	return nil
}

func automationWriteError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		httputil.RespondError(w, 404, "automation_not_found")
		return
	}
	if strings.Contains(err.Error(), "forbidden") {
		httputil.RespondError(w, 403, "forbidden")
		return
	}
	if errors.Is(err, v1candidate.ErrAllocationResolution) {
		httputil.RespondError(w, 409, "automation_revision_conflict")
		return
	}
	httputil.RespondError(w, 409, "automation_save_failed")
}
