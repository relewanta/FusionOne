package r1profile

import (
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"io"
	"net/http"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/httputil"
)

type userNotificationDTO struct {
	Reminders  bool   `json:"reminders"`
	Traffic    bool   `json:"traffic"`
	Support    bool   `json:"support"`
	Marketing  bool   `json:"marketing"`
	Timezone   string `json:"timezone"`
	QuietHours bool   `json:"quiet_hours"`
	QuietStart int    `json:"quiet_start"`
	QuietEnd   int    `json:"quiet_end"`
}

func (s *CanonicalIngress) userNotifications(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("user_token")
	if err != nil {
		unauthorized(w)
		return
	}
	u, _, err := s.user(r.Context(), cookie.Value)
	if err != nil {
		unauthorized(w)
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: u.ID.String()})
	if r.Method == http.MethodGet {
		v, e := s.benefits.ReadNotificationPreferences(ctx, u.ID)
		if e != nil {
			unavailable(w)
			return
		}
		httputil.RespondJSON(w, 200, notificationDTO(v))
		return
	}
	var v userNotificationDTO
	if r.Method == http.MethodPost {
		var timezone struct {
			Timezone string `json:"timezone"`
		}
		if decodeUserNotification(w, r, &timezone) != nil {
			httputil.RespondError(w, 400, "invalid_notification_preferences")
			return
		}
		current, e := s.benefits.ReadNotificationPreferences(ctx, u.ID)
		if e != nil {
			unavailable(w)
			return
		}
		v = notificationDTO(current)
		v.Timezone = timezone.Timezone
	} else if r.Method == http.MethodPut {
		if decodeUserNotification(w, r, &v) != nil {
			httputil.RespondError(w, 400, "invalid_notification_preferences")
			return
		}
	} else {
		httputil.RespondError(w, 405, "method_not_allowed")
		return
	}
	err = s.benefits.UpdateNotificationPreferences(ctx, u.ID, v.runtime())
	if errors.Is(err, auth.ErrRestoreSession) {
		unauthorized(w)
		return
	}
	if errors.Is(err, actor.ErrForbidden) {
		httputil.RespondError(w, 403, "forbidden")
		return
	}
	if errors.Is(err, v1candidate.ErrBenefitIneligible) {
		httputil.RespondError(w, 409, "current_consent_required")
		return
	}
	if errors.Is(err, v1candidate.ErrBenefitSource) {
		httputil.RespondError(w, 400, "invalid_notification_preferences")
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	updated, e := s.benefits.ReadNotificationPreferences(ctx, u.ID)
	if e != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, 200, notificationDTO(updated))
}

func (v userNotificationDTO) runtime() v1candidate.UserNotificationPreferences {
	return v1candidate.UserNotificationPreferences{Reminders: v.Reminders, Traffic: v.Traffic, Support: v.Support, Marketing: v.Marketing, Timezone: v.Timezone, QuietHours: v.QuietHours, QuietStart: v.QuietStart, QuietEnd: v.QuietEnd}
}
func notificationDTO(v v1candidate.UserNotificationPreferences) userNotificationDTO {
	return userNotificationDTO{Reminders: v.Reminders, Traffic: v.Traffic, Support: v.Support, Marketing: v.Marketing, Timezone: v.Timezone, QuietHours: v.QuietHours, QuietStart: v.QuietStart, QuietEnd: v.QuietEnd}
}
func decodeUserNotification(w http.ResponseWriter, r *http.Request, out any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("trailing_json")
	}
	return nil
}

func (s *CanonicalIngress) recordNotificationOpen(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("user_token")
	if err != nil {
		unauthorized(w)
		return
	}
	u, _, err := s.user(r.Context(), cookie.Value)
	if err != nil {
		unauthorized(w)
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if decodeUserNotification(w, r, &req) != nil {
		httputil.RespondError(w, 400, "invalid_notification_token")
		return
	}
	token, err := uuid.Parse(req.Token)
	if err != nil || token == uuid.Nil || token.String() != req.Token {
		httputil.RespondError(w, 400, "invalid_notification_token")
		return
	}
	// The existing notification worker issues click_token only when it creates
	// a delivery row and marks it delivered after transport acceptance. Attribute
	// a click only against that committed delivery, scoped to the authenticated
	// account; repeats are idempotent.
	result, err := s.security.DB().ExecContext(r.Context(), `UPDATE notification_outbox
	 SET clicked_at=COALESCE(clicked_at,clock_timestamp())
	 WHERE user_id=$1 AND click_token=$2 AND delivered_at IS NOT NULL`, u.ID, token)
	if err != nil {
		unavailable(w)
		return
	}
	if _, err = result.RowsAffected(); err != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}

func (s *CanonicalIngress) completeOnboarding(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("user_token")
	if err != nil {
		unauthorized(w)
		return
	}
	u, _, err := s.user(r.Context(), cookie.Value)
	if err != nil {
		unauthorized(w)
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: u.ID.String()})
	err = s.benefits.MarkOnboardingComplete(ctx, u.ID)
	if errors.Is(err, auth.ErrRestoreSession) {
		unauthorized(w)
		return
	}
	if errors.Is(err, actor.ErrForbidden) {
		httputil.RespondError(w, 403, "forbidden")
		return
	}
	if errors.Is(err, v1candidate.ErrBenefitIneligible) {
		httputil.RespondError(w, 409, "account_not_available")
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
