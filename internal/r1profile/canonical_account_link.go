package r1profile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/recovery"
)

func (s *CanonicalIngress) sendAccountEmailCode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	claims := middleware.GetUserClaims(r.Context())
	cookie, cookieErr := r.Cookie("user_token")
	if claims == nil || cookieErr != nil {
		unauthorized(w)
		return
	}
	user, _, err := s.user(r.Context(), cookie.Value)
	if err != nil || user.ID != claims.UserID {
		unauthorized(w)
		return
	}
	if s.c.OTP == nil {
		httputil.RespondError(w, 503, "email_delivery_unavailable")
		return
	}
	var req struct {
		Email string `json:"email"`
	}
	if decodeRuntimeJSONFromRequest(w, r, 2048, &req) != nil {
		httputil.RespondError(w, 400, "invalid_email")
		return
	}
	email, err := v1candidate.CanonicalEmail(req.Email)
	if err != nil {
		http.Error(w, `{"code":"invalid_email"}`, http.StatusBadRequest)
		return
	}
	if !s.rate(r, "link_email_ip:"+httputil.GetRealIP(r), 5, 5*time.Minute) || !s.rate(r, "link_email:"+email, 3, 5*time.Minute) {
		httputil.RespondError(w, 429, "too_many_requests")
		return
	}
	if err = s.c.OTP.Send(r.Context(), email); err != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}

func (s *CanonicalIngress) verifyAccountEmailCode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	claims := middleware.GetUserClaims(r.Context())
	cookie, cookieErr := r.Cookie("user_token")
	if claims == nil || cookieErr != nil {
		unauthorized(w)
		return
	}
	user, _, err := s.user(r.Context(), cookie.Value)
	if err != nil || user.ID != claims.UserID {
		unauthorized(w)
		return
	}
	if s.c.OTP == nil || s.reader == nil || claims.UserID == uuid.Nil {
		unavailable(w)
		return
	}
	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if decodeRuntimeJSONFromRequest(w, r, 2048, &req) != nil {
		httputil.RespondError(w, 400, "invalid_request")
		return
	}
	email, err := v1candidate.CanonicalEmail(req.Email)
	if err != nil {
		httputil.RespondError(w, 400, "invalid_email")
		return
	}
	if !s.rate(r, "link_email_verify_ip:"+httputil.GetRealIP(r), 15, 5*time.Minute) {
		httputil.RespondError(w, 429, "too_many_requests")
		return
	}
	epoch, err := s.c.OTP.Verify(r.Context(), email, req.Code)
	if err != nil || epoch == "" {
		httputil.RespondError(w, 400, "invalid_or_expired_code")
		return
	}
	err = s.reader.WithCurrentEpoch(r.Context(), epoch, s.c.Now(), func(ctx context.Context) error {
		return s.users.LinkVerifiedEmail(ctx, user.ID, email)
	})
	switch {
	case errors.Is(err, v1candidate.ErrIdentityConflict):
		httputil.RespondError(w, 409, "email_already_linked")
	case err != nil:
		unavailable(w)
	default:
		httputil.RespondJSON(w, 200, map[string]any{"success": true, "message": "Email привязан к вашему аккаунту."})
	}
}

func decodeRuntimeJSONFromRequest(w http.ResponseWriter, r *http.Request, limit int64, dst any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || recovery.ValidateJSONStructure(raw) != nil {
		return errors.New("invalid_json")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid_json")
	}
	return nil
}
