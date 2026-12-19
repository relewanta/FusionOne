package r1profile

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/httputil"
)

func (s *CanonicalIngress) supportQueue(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset := 0
	if raw := q.Get("offset"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 || v > 1000000 {
			httputil.RespondError(w, 400, "support_page_invalid")
			return
		}
		offset = v
	}
	status, query := q.Get("status"), strings.TrimSpace(q.Get("q"))
	if (status != "" && status != "all" && status != "open" && status != "closed") || !utf8.ValidString(query) || utf8.RuneCountInString(query) > 200 || strings.ContainsRune(query, 0) {
		httputil.RespondError(w, 400, "support_filter_invalid")
		return
	}
	page, err := s.support.R1SupportQueue(r.Context(), supportdto.QueueQuery{Status: status, Query: query, Offset: offset, Waiting: q.Get("waiting") == "true", Summary: q.Get("summary") == "true"})
	if err != nil {
		supportError(w, err)
		return
	}
	w.Header().Set("X-Support-Total", strconv.FormatInt(page.Total, 10))
	w.Header().Set("X-Support-Open", strconv.FormatInt(page.OpenCount, 10))
	w.Header().Set("X-Support-Unread", strconv.FormatInt(page.UnreadCount, 10))
	httputil.RespondJSON(w, 200, page.Tickets)
}
func (s *CanonicalIngress) supportTicketRead(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TicketID string `json:"ticket_id"`
		Through  int64  `json:"through_id"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || decodeRuntimeJSON(string(raw), &req) != nil || req.Through < 1 || !supportTicketID(req.TicketID) {
		httputil.RespondError(w, 400, "support_cursor_invalid")
		return
	}
	if err = s.support.ReadR1SupportTicket(r.Context(), req.TicketID, req.Through); err != nil {
		supportError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
func (s *CanonicalIngress) supportTicketClose(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TicketID string `json:"ticket_id"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || decodeRuntimeJSON(string(raw), &req) != nil || !supportTicketID(req.TicketID) {
		httputil.RespondError(w, 400, "support_request_invalid")
		return
	}
	if err = s.support.CloseR1SupportTicket(r.Context(), req.TicketID); err != nil {
		supportError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}

func supportTicketID(v string) bool {
	id, err := uuid.Parse(v)
	return err == nil && id != uuid.Nil && id.String() == v
}

func (s *CanonicalIngress) supportTicketClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TicketID string `json:"ticket_id"`
		Release  bool   `json:"release"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || decodeRuntimeJSON(string(raw), &req) != nil || !supportTicketID(req.TicketID) {
		httputil.RespondError(w, 400, "support_request_invalid")
		return
	}
	if err = s.support.ClaimR1SupportTicket(r.Context(), req.TicketID, req.Release); err != nil {
		supportError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
