package r1profile

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/httputil"
)

type internalSupportNote struct {
	ID        int64  `json:"id"`
	Author    string `json:"author"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

func (s *CanonicalIngress) supportInternalNotes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	principal := actor.FromContext(r.Context())
	adminID, err := strconv.Atoi(principal.ID)
	if err != nil || principal.Authorize(actor.Support, "") != nil {
		unauthorized(w)
		return
	}
	if r.Method == http.MethodGet {
		ticket := r.URL.Query().Get("ticket_id")
		id, parseErr := uuid.Parse(ticket)
		if parseErr != nil || id == uuid.Nil || id.String() != ticket {
			httputil.RespondError(w, 400, "support_request_invalid")
			return
		}
		rows, queryErr := s.security.DB().QueryContext(r.Context(), `SELECT n.id,COALESCE(NULLIF(a.name,''),a.login),n.text,n.created_at::text
 FROM support_internal_notes n LEFT JOIN admin_users a ON a.id=n.admin_id
 WHERE n.ticket_id=$1 ORDER BY n.id DESC LIMIT 50`, id)
		if queryErr != nil {
			unavailable(w)
			return
		}
		defer rows.Close()
		out := make([]internalSupportNote, 0, 50)
		for rows.Next() {
			var n internalSupportNote
			if err = rows.Scan(&n.ID, &n.Author, &n.Text, &n.CreatedAt); err != nil {
				unavailable(w)
				return
			}
			out = append(out, n)
		}
		if rows.Err() != nil {
			unavailable(w)
			return
		}
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
		httputil.RespondJSON(w, 200, out)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		httputil.RespondError(w, 405, "method_not_allowed")
		return
	}
	var req struct {
		TicketID string `json:"ticket_id"`
		Text     string `json:"text"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 20<<10))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&req); err != nil || decoder.Decode(new(any)) != io.EOF {
		httputil.RespondError(w, 400, "support_request_invalid")
		return
	}
	id, parseErr := uuid.Parse(req.TicketID)
	req.Text = strings.TrimSpace(req.Text)
	if parseErr != nil || id == uuid.Nil || id.String() != req.TicketID || !utf8.ValidString(req.Text) || utf8.RuneCountInString(req.Text) < 1 || utf8.RuneCountInString(req.Text) > 4096 {
		httputil.RespondError(w, 400, "support_request_invalid")
		return
	}
	db := s.security.DB()
	tx, err := db.BeginTx(r.Context(), nil)
	if err != nil {
		unavailable(w)
		return
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM support_tickets WHERE id=$1)`, id).Scan(&exists); err != nil || !exists {
		httputil.RespondError(w, 404, "support_ticket_not_found")
		return
	}
	var noteID int64
	if err = tx.QueryRowContext(r.Context(), `INSERT INTO support_internal_notes(ticket_id,admin_id,text) VALUES($1,$2,$3) RETURNING id`, id, adminID, req.Text).Scan(&noteID); err != nil {
		unavailable(w)
		return
	}
	if _, err = tx.ExecContext(r.Context(), `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,$2,'support_internal_note','support_note_created',jsonb_build_object('ticket_id',$3::text,'note_id',$4::bigint))`, uuid.NewString(), principal.ID, id, noteID); err != nil {
		unavailable(w)
		return
	}
	if err = tx.Commit(); err != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, 201, map[string]bool{"success": true})
}
