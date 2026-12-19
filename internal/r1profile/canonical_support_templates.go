package r1profile

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/httputil"
)

func (s *CanonicalIngress) supportTemplates(w http.ResponseWriter, r *http.Request) {
	templateError := func(err error) {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			httputil.RespondError(w, 404, "support_template_not_found")
		case errors.Is(err, v1candidate.ErrSupportTemplateInput):
			httputil.RespondError(w, 400, "support_template_invalid")
		default:
			supportError(w, err)
		}
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		list, err := s.support.R1SupportTemplates(r.Context())
		if err != nil {
			templateError(err)
			return
		}
		httputil.RespondJSON(w, 200, list)
		return
	}
	if actor.FromContext(r.Context()).Authorize(actor.Owner, "") != nil {
		httputil.RespondError(w, 403, "actor_forbidden")
		return
	}
	if r.Method == http.MethodPost {
		var req struct {
			Title string `json:"title"`
			Text  string `json:"text"`
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32768))
		if err != nil || decodeRuntimeJSON(string(raw), &req) != nil {
			httputil.RespondError(w, 400, "support_template_invalid")
			return
		}
		if err = s.support.CreateR1SupportTemplate(r.Context(), req.Title, req.Text); err != nil {
			templateError(err)
			return
		}
	} else if r.Method == http.MethodDelete {
		id, err := strconv.Atoi(r.URL.Query().Get("id"))
		if err != nil || id < 1 {
			httputil.RespondError(w, 400, "support_template_invalid")
			return
		}
		revision := strings.Trim(r.Header.Get("If-Match"), `"`)
		if strings.TrimSpace(revision) == "" {
			httputil.RespondError(w, 428, "revision_required")
			return
		}
		if len(revision) > 128 || revision == "*" || strings.HasPrefix(revision, "W/") || strings.ContainsAny(revision, ",\r\n") {
			httputil.RespondError(w, 400, "revision_invalid")
			return
		}
		if err = s.support.DeleteR1SupportTemplate(r.Context(), id, revision); err != nil {
			templateError(err)
			return
		}
	} else {
		w.Header().Set("Allow", "GET, HEAD, POST, DELETE")
		httputil.RespondError(w, 405, "method_not_allowed")
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
