package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"
)

var ErrNotificationConflict = errors.New("настройки изменились; обновите страницу")

type NotificationPreferences struct {
	Reminders  bool   `json:"reminders"`
	Traffic    bool   `json:"traffic"`
	Support    bool   `json:"support"`
	Marketing  bool   `json:"marketing"`
	Timezone   string `json:"timezone"`
	QuietHours bool   `json:"quiet_hours"`
	QuietStart int    `json:"quiet_start"`
	QuietEnd   int    `json:"quiet_end"`
	Revision   int64  `json:"revision"`
}

func DefaultNotificationPreferences() NotificationPreferences {
	return NotificationPreferences{Reminders: true, Traffic: true, Support: true, Timezone: "Europe/Moscow", QuietStart: 22, QuietEnd: 9}
}
func (p NotificationPreferences) Validate() error {
	if p.Timezone == "" || len(p.Timezone) > 80 || p.Timezone == "Local" || strings.Contains(p.Timezone, "..") {
		return fmt.Errorf("выберите часовой пояс")
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil {
		return fmt.Errorf("неизвестный часовой пояс")
	}
	if p.QuietStart < 0 || p.QuietStart > 23 || p.QuietEnd < 0 || p.QuietEnd > 23 || p.QuietHours && p.QuietStart == p.QuietEnd {
		return fmt.Errorf("проверьте время тихих часов")
	}
	return nil
}
func (r *Repository) NotificationPreferences(ctx context.Context, user uuid.UUID) (NotificationPreferences, error) {
	p := DefaultNotificationPreferences()
	err := r.db.QueryRowContext(ctx, `SELECT reminders,traffic,support,marketing,timezone,quiet_hours,quiet_start,quiet_end,revision FROM notification_preferences WHERE user_id=$1`, user).Scan(&p.Reminders, &p.Traffic, &p.Support, &p.Marketing, &p.Timezone, &p.QuietHours, &p.QuietStart, &p.QuietEnd, &p.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return p, err
}
func (r *Repository) SaveNotificationPreferences(ctx context.Context, user uuid.UUID, p NotificationPreferences) error {
	if err := p.Validate(); err != nil {
		return err
	}
	var revision int64
	err := r.db.QueryRowContext(ctx, `INSERT INTO notification_preferences AS p(user_id,reminders,traffic,support,marketing,timezone,quiet_hours,quiet_start,quiet_end,marketing_consent_at)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,CASE WHEN $5 THEN NOW() ELSE NULL END WHERE $10::bigint=0 OR EXISTS(SELECT 1 FROM notification_preferences WHERE user_id=$1 AND revision=$10)
 ON CONFLICT(user_id) DO UPDATE SET reminders=$2,traffic=$3,support=$4,marketing=$5,timezone=$6,quiet_hours=$7,quiet_start=$8,quiet_end=$9,
 marketing_consent_at=CASE WHEN $5 AND NOT p.marketing THEN NOW() WHEN NOT $5 THEN NULL ELSE p.marketing_consent_at END,updated_at=NOW(),revision=p.revision+1
 WHERE p.revision=$10 RETURNING revision`, user, p.Reminders, p.Traffic, p.Support, p.Marketing, p.Timezone, p.QuietHours, p.QuietStart, p.QuietEnd, p.Revision).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotificationConflict
	}
	return err
}

type NotificationScenario struct {
	ID       string `json:"id"`
	Enabled  bool   `json:"enabled"`
	Hours    int    `json:"hours"`
	Body     string `json:"body"`
	Button   string `json:"button"`
	Action   string `json:"action"`
	Revision int64  `json:"revision"`
}

func (s NotificationScenario) Validate() error {
	if s.Hours < 0 || s.Hours > 2160 || strings.TrimSpace(s.Body) == "" || utf8.RuneCountInString(s.Body) > 2000 || strings.TrimSpace(s.Button) == "" || strings.ContainsAny(s.Button, "\r\n") || utf8.RuneCountInString(s.Button) > 64 {
		return fmt.Errorf("проверьте текст, кнопку и время отправки")
	}
	switch s.Action {
	case "billing", "setup", "home", "bypass", "support":
	default:
		return fmt.Errorf("неизвестный экран кнопки")
	}
	for _, part := range strings.Split(s.Body, "{")[1:] {
		key, _, ok := strings.Cut(part, "}")
		if !ok || key != "date" && key != "time" && key != "remaining_gb" {
			return fmt.Errorf("доступны только {date}, {time}, {remaining_gb}")
		}
	}
	return nil
}
func (r *Repository) NotificationScenarios(ctx context.Context) ([]NotificationScenario, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,enabled,hours,body,button,action,revision FROM notification_scenarios ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotificationScenario{}
	for rows.Next() {
		var s NotificationScenario
		if err = rows.Scan(&s.ID, &s.Enabled, &s.Hours, &s.Body, &s.Button, &s.Action, &s.Revision); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
func (r *Repository) SaveNotificationScenario(ctx context.Context, s NotificationScenario) error {
	if err := s.Validate(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `UPDATE notification_scenarios SET enabled=$2,hours=$3,body=$4,button=$5,action=$6,revision=revision+1 WHERE id=$1 AND revision=$7`, s.ID, s.Enabled, s.Hours, s.Body, s.Button, s.Action, s.Revision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotificationConflict
	}
	return err
}

type CustomerNotification struct {
	Key       string
	UserID    uuid.UUID
	Kind      string
	Expiry    sql.NullTime
	Quota     sql.NullInt64
	Payload   json.RawMessage
	Token     string
	Lease     string
	CreatedAt time.Time
	Attempts  int
}

func (r *Repository) ClaimCustomerNotification(ctx context.Context) (*CustomerNotification, error) {
	n := &CustomerNotification{Lease: uuid.NewString()}
	err := r.db.QueryRowContext(ctx, `WITH candidate AS (SELECT event_key FROM notification_outbox WHERE kind<>'automation' AND delivered_at IS NULL AND cancelled_at IS NULL AND failed_at IS NULL AND next_attempt_at<=NOW() ORDER BY next_attempt_at,event_key LIMIT 1 FOR UPDATE SKIP LOCKED)
 UPDATE notification_outbox n SET lease=$1,next_attempt_at=NOW()+INTERVAL '2 minutes',attempts=attempts+1 FROM candidate c WHERE n.event_key=c.event_key
 RETURNING n.event_key,n.user_id,n.kind,n.expected_expiry,n.quota_bytes,n.payload,n.click_token::text,n.created_at,n.attempts`, n.Lease).Scan(&n.Key, &n.UserID, &n.Kind, &n.Expiry, &n.Quota, &n.Payload, &n.Token, &n.CreatedAt, &n.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return n, err
}
func (r *Repository) FinishCustomerNotification(ctx context.Context, n *CustomerNotification, status, body, reason string, next time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE notification_outbox SET body=CASE WHEN $4<>'' THEN $4 ELSE body END,
 delivered_at=CASE WHEN $3='sent' THEN NOW() ELSE delivered_at END,cancelled_at=CASE WHEN $3='cancelled' THEN NOW() ELSE cancelled_at END,
 failed_at=CASE WHEN $3='failed' THEN NOW() ELSE failed_at END,last_error=CASE WHEN $3 IN ('retry','failed','cancelled') THEN $5 ELSE '' END,
 lease='',next_attempt_at=$6 WHERE event_key=$1 AND lease=$2`, n.Key, n.Lease, status, body, reason, next)
	return err
}
func (r *Repository) RecordNotificationClick(ctx context.Context, user uuid.UUID, token uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE notification_outbox SET clicked_at=COALESCE(clicked_at,NOW()) WHERE user_id=$1 AND click_token=$2 AND delivered_at IS NOT NULL`, user, token)
	return err
}
func (r *Repository) MarketingAllowed(ctx context.Context, user uuid.UUID) (bool, error) {
	var allowed bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM notification_preferences WHERE user_id=$1 AND marketing AND marketing_consent_at IS NOT NULL)`, user).Scan(&allowed)
	return allowed, err
}
func (r *Repository) TrafficNotificationState(ctx context.Context, user uuid.UUID) (quota, remaining, threshold int64, enabled bool, err error) {
	err = r.db.QueryRowContext(ctx, `SELECT a.purchased_bytes,a.purchased_bytes-a.observed_bytes,a.low_warning_bytes,c.enabled FROM bypass_accounts a CROSS JOIN bypass_config c WHERE a.user_id=$1 AND c.id=TRUE`, user).Scan(&quota, &remaining, &threshold, &enabled)
	return
}

// SyncNotificationTimezone changes only the timezone; notification opt-ins and
// quiet hours are preserved even when another device edits them concurrently.
func (r *Repository) SyncNotificationTimezone(ctx context.Context, user uuid.UUID, zone string) error {
	p := DefaultNotificationPreferences()
	p.Timezone = zone
	if err := p.Validate(); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO notification_preferences AS p(user_id,timezone) VALUES($1,$2) ON CONFLICT(user_id) DO UPDATE SET timezone=EXCLUDED.timezone,updated_at=NOW(),revision=p.revision+1 WHERE p.timezone IS DISTINCT FROM EXCLUDED.timezone`, user, zone)
	return err
}
