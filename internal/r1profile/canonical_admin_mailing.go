package r1profile

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/hibiken/asynq"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/worker"
)

func (s *CanonicalIngress) adminMailing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || s.mailingQueue == nil {
		if r.Method != http.MethodPost {
			http.Error(w, "method_not_allowed", http.StatusMethodNotAllowed)
		} else {
			unavailable(w)
		}
		return
	}
	var req struct {
		Text      string `json:"text"`
		Buttons   string `json:"buttons"`
		RequestID string `json:"request_id"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 32768); err != nil {
		http.Error(w, "invalid_mailing", http.StatusBadRequest)
		return
	}
	text, buttons, key, err := admin.PrepareOwnerMailing(req.Text, req.Buttons, req.RequestID)
	if err != nil {
		http.Error(w, "invalid_mailing", http.StatusBadRequest)
		return
	}
	tx, err := s.security.DB().BeginTx(r.Context(), nil)
	if err != nil {
		unavailable(w)
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended('fusion:r1-mailing:'||$1,0))`, key.String()); err != nil {
		unavailable(w)
		return
	}
	var id int
	created := true
	err = tx.QueryRowContext(r.Context(), `INSERT INTO mailings(text_content,media_type,media_file_id,reply_markup,status,request_key)
	 VALUES($1,'text','',$2,'pending',$3) ON CONFLICT(request_key) DO NOTHING RETURNING id`, text, buttons, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		created = false
		err = tx.QueryRowContext(r.Context(), `SELECT id FROM mailings WHERE request_key=$1 AND text_content=$2 AND reply_markup=$3`, key, text, buttons).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "mailing_request_conflict", http.StatusConflict)
			return
		}
	}
	if err != nil {
		unavailable(w)
		return
	}
	if created {
		if err = writeCanonicalAdminAudit(r.Context(), tx, "mailing_create", map[string]any{"mailing_id": strconv.Itoa(id)}); err != nil {
			unavailable(w)
			return
		}
	}
	if err = tx.Commit(); err != nil {
		unavailable(w)
		return
	}
	payload, _ := json.Marshal(map[string]int{"mailing_id": id})
	_, err = s.mailingQueue.EnqueueContext(r.Context(), asynq.NewTask(worker.TaskMailingProcess, payload), asynq.Queue("r1-mailing"), asynq.TaskID("r1-admin-mailing-"+strconv.Itoa(id)), asynq.MaxRetry(10))
	if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]any{"success": true, "mailing_id": id})
}
