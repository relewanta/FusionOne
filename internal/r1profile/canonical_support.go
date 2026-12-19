package r1profile

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"mime"
	"net/http"
	"remnawave-fusion/internal/http/supportupload"
	"remnawave-fusion/internal/middleware"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

type supportSessionKey struct{}
type supportSession struct {
	owner, hash, epoch string
	fileID             string
	fileAuthorize      func(time.Time, string, time.Time) error
	revision           int64
	issued, expires    time.Time
}
type canonicalSupportAuthority struct{ now func() time.Time }

func (a canonicalSupportAuthority) AuthorizeSupport(ctx context.Context, tx *sql.Tx, p actor.Principal, owner string) error {
	proof, ok := ctx.Value(supportSessionKey{}).(supportSession)
	if !ok || a.now == nil || proof.epoch == "" {
		return actor.ErrForbidden
	}
	now := a.now()
	// Same inbound publication fence as other canonical authenticated consumers.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('fusion:inbound-policy',0))`); err != nil {
		return err
	}
	var epoch string
	var held bool
	var completed sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold,restore_completed_at FROM security_recovery_state WHERE singleton FOR SHARE`).Scan(&epoch, &held, &completed); err != nil || held || epoch != proof.epoch || !completed.Valid {
		return actor.ErrForbidden
	}
	if p.Kind == actor.Worker {
		if p.Channel == actor.Job && p.ID == "support-file-download" && validSupportID(proof.fileID) && p.AccountID == proof.fileID && proof.fileAuthorize != nil {
			return proof.fileAuthorize(now, epoch, completed.Time)
		}
		return actor.ErrForbidden
	}
	if p.Kind == actor.Staff {
		return repository.AuthorizeSupportTransaction(ctx, tx)
	}
	if p.Authorize(actor.Self, owner) != nil || proof.owner != owner || proof.hash == "" || proof.revision < 1 || proof.issued.IsZero() || proof.issued.After(now) || !proof.expires.After(now) {
		return actor.ErrForbidden
	}
	var revision int64
	var state string
	if err := tx.QueryRowContext(ctx, `SELECT revision,access_state FROM users WHERE id=$1 FOR SHARE`, owner).Scan(&revision, &state); err != nil || revision != proof.revision || state != "enabled" {
		return actor.ErrForbidden
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('fusion:session:'||$1,0))`, proof.hash); err != nil {
		return err
	}
	var denied bool
	err := tx.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind='user' AND subject_id=$1 AND kind IN ('role_remove','ban','auth_revision','password_change'))
 OR EXISTS(SELECT 1 FROM revoked_sessions WHERE token_hash=$2 AND expires_at>$4)
 OR EXISTS(SELECT 1 FROM session_barriers WHERE kind='user' AND subject=$1 AND not_before>=$3)`, owner, proof.hash, proof.issued, now).Scan(&denied)
	if err != nil || denied {
		return actor.ErrForbidden
	}
	return nil
}
func (s *CanonicalIngress) bindSupport(ctx context.Context) error {
	store, err := v1candidate.NewSupportStore(ctx, s.security.DB(), canonicalSupportAuthority{s.c.Now}, s.c.Now)
	if err != nil {
		return err
	}
	s.support, err = service.NewSupportService(s.c.Config, nil, nil, s.c.Now).WithR1Support(store)
	return err
}
func (s *CanonicalIngress) supportUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("user_token")
		if err != nil {
			unauthorized(w)
			return
		}
		u, claims, err := s.user(r.Context(), cookie.Value)
		if err != nil || claims.ExpiresAt == nil {
			unauthorized(w)
			return
		}
		p := actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: u.ID.String()}
		ctx := actor.WithContext(r.Context(), p)
		ctx = context.WithValue(ctx, supportSessionKey{}, supportSession{owner: p.ID, hash: repository.SessionTokenDigest(cookie.Value), epoch: claims.RestoreEpoch, revision: u.Revision, issued: claims.SessionIssuedAt(), expires: claims.ExpiresAt.Time})
		next(w, r.WithContext(ctx))
	}
}
func (s *CanonicalIngress) supportStaff(next http.HandlerFunc) http.HandlerFunc {
	return s.staffRequest(func(w http.ResponseWriter, r *http.Request) {
		policy, err := s.policy(r.Context())
		if err != nil {
			unavailable(w)
			return
		}
		ctx := context.WithValue(r.Context(), supportSessionKey{}, supportSession{epoch: policy.Epoch})
		next(w, r.WithContext(ctx))
	}, false)
}
func supportError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, actor.ErrForbidden):
		httputil.RespondError(w, 403, "support_forbidden")
	case errors.Is(err, repository.ErrSupportRate):
		httputil.RespondError(w, 429, "support_rate_limited")
	case errors.Is(err, v1candidate.ErrSupportConflict):
		httputil.RespondError(w, 409, "support_request_conflict")
	case errors.Is(err, service.ErrSupportText):
		httputil.RespondError(w, 400, "support_text_invalid")
	default:
		unavailable(w)
	}
}
func (s *CanonicalIngress) sendSupport(w http.ResponseWriter, r *http.Request) {
	// Preserve the existing Web support per-IP budget in addition to durable
	// cross-channel actor admission. Authentication has already completed.
	if actor.FromContext(r.Context()).Kind == actor.User && !s.c.State.IncrementRateLimitContext(r.Context(), "support_msg_ip:"+httputil.GetRealIP(r), supportdto.RequestsPerMinute, time.Minute) {
		httputil.RespondError(w, 429, "support_rate_limited")
		return
	}

	var req struct {
		Text      string `json:"text"`
		RequestID string `json:"request_id"`
		TicketID  string `json:"ticket_id"`
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	r = r.WithContext(ctx)
	var data []byte
	var name string
	multipartRequest := false
	kind, _, parseErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") && (parseErr != nil || kind != "multipart/form-data") {
		httputil.RespondError(w, 400, "support_request_invalid")
		return
	}
	if kind == "multipart/form-data" {
		multipartRequest = true
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Minute))
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
		release, ok := middleware.AcquireSupportUploadContext(w, r)
		if !ok {
			return
		}
		defer release()
		r.Body = http.MaxBytesReader(w, r.Body, service.SupportMultipartLimit)
		parseErr = r.ParseMultipartForm(1 << 20)
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if parseErr != nil {
			httputil.RespondError(w, 400, "support_request_invalid")
			return
		}
		for key, values := range r.MultipartForm.Value {
			if len(values) != 1 || (key != "text" && key != "request_id" && key != "ticket_id") {
				httputil.RespondError(w, 400, "support_request_invalid")
				return
			}
		}
		if len(r.MultipartForm.File) != 1 || len(r.MultipartForm.File["file"]) != 1 {
			httputil.RespondError(w, 400, "support_request_invalid")
			return
		}
		req.Text = r.FormValue("text")
		req.RequestID = r.FormValue("request_id")
		req.TicketID = r.FormValue("ticket_id")
	} else {
		raw, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
		if readErr != nil || decodeRuntimeJSON(string(raw), &req) != nil {
			httputil.RespondError(w, 400, "support_request_invalid")
			return
		}
	}
	if p := actor.FromContext(r.Context()); p.Kind == actor.User && req.TicketID != "" {
		httputil.RespondError(w, 400, "support_request_invalid")
		return
	}
	// Existing frontend uses Idempotency-Key; body form is accepted only if equal.
	if h := r.Header.Get("Idempotency-Key"); h != "" {
		if req.RequestID != "" && req.RequestID != h {
			httputil.RespondError(w, 400, "support_request_invalid")
			return
		}
		req.RequestID = h
	}
	id, err := uuid.Parse(req.RequestID)
	if err != nil || id == uuid.Nil || id.String() != req.RequestID {
		httputil.RespondError(w, 400, "support_request_invalid")
		return
	}
	command := supportdto.Command{RequestID: req.RequestID, TicketID: req.TicketID, Text: req.Text}
	var m supportdto.Message
	if multipartRequest {
		if len(req.Text) > 16384 || (req.TicketID != "" && !validSupportID(req.TicketID)) {
			httputil.RespondError(w, 400, "support_request_invalid")
			return
		}
		file, header, e := r.FormFile("file")
		if e != nil {
			httputil.RespondError(w, 400, "support_request_invalid")
			return
		}
		defer file.Close()
		var releaseMemory func()
		var ok bool
		data, _, releaseMemory, ok = supportupload.Read(w, r, file, header)
		if !ok {
			return
		}
		defer releaseMemory()
		name = header.Filename
		m, err = s.support.SendR1SupportFile(r.Context(), command, data, name)
	} else {
		m, err = s.support.SendR1Support(r.Context(), command)
	}
	if err != nil {
		supportError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, map[string]any{"success": true, "message": m})
}
func (s *CanonicalIngress) supportMessages(w http.ResponseWriter, r *http.Request) {
	var before int64
	var err error
	if raw := r.URL.Query().Get("before_id"); raw != "" {
		before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || before < 1 {
			httputil.RespondError(w, 400, "support_cursor_invalid")
			return
		}
	}
	ticket := r.URL.Query().Get("ticket_id")
	list, more, err := s.support.R1SupportMessages(r.Context(), ticket, before)
	if err != nil {
		supportError(w, err)
		return
	}
	w.Header().Set("X-Support-Has-More", strconv.FormatBool(more))
	httputil.RespondJSON(w, 200, list)
}

func (s *CanonicalIngress) supportState(w http.ResponseWriter, r *http.Request) {
	state, err := s.support.R1SupportState(r.Context())
	if err != nil {
		supportError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, state)
}
func (s *CanonicalIngress) supportRead(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Through int64 `json:"through_id"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || decodeRuntimeJSON(string(raw), &req) != nil || req.Through < 1 {
		httputil.RespondError(w, 400, "support_cursor_invalid")
		return
	}
	if err = s.support.ReadR1Support(r.Context(), req.Through); err != nil {
		supportError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}

func validSupportID(raw string) bool {
	id, err := uuid.Parse(raw)
	return err == nil && id != uuid.Nil && id.String() == raw
}
