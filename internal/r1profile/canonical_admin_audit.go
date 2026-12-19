package r1profile

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/httputil"
)

// adminAudit reads the append-only, safe-diff R1 audit. It deliberately does
// not project the legacy HTTP request journal, which is not part of the R1 DB.
func (s *CanonicalIngress) adminAudit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	before := strings.TrimSpace(r.URL.Query().Get("before"))
	if before != "" {
		if id, err := uuid.Parse(before); err != nil || id == uuid.Nil || id.String() != before {
			http.Error(w, "invalid_cursor", http.StatusBadRequest)
			return
		}
	}
	rows, err := s.security.DB().QueryContext(r.Context(), `SELECT id::text,actor,reason,action,safe_diff,occurred_at
 FROM admin_audit WHERE $1='' OR (occurred_at,id)<(SELECT occurred_at,id FROM admin_audit WHERE id=$1::uuid)
 ORDER BY occurred_at DESC,id DESC LIMIT 51`, before)
	if err != nil {
		unavailable(w)
		return
	}
	defer rows.Close()
	type event struct {
		ID         string          `json:"id"`
		Actor      string          `json:"actor"`
		Reason     string          `json:"reason"`
		Action     string          `json:"action"`
		SafeDiff   json.RawMessage `json:"safe_diff"`
		OccurredAt time.Time       `json:"occurred_at"`
	}
	events := make([]event, 0, 50)
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.ID, &e.Actor, &e.Reason, &e.Action, &e.SafeDiff, &e.OccurredAt); err != nil {
			unavailable(w)
			return
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		unavailable(w)
		return
	}
	next := ""
	if len(events) > 50 {
		events = events[:50]
		next = events[49].ID
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]any{"data": events, "next_before": next})
}
