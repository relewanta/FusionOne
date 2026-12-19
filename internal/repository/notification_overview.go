package repository

import (
	"context"
	"time"
)

type NotificationHistoryItem struct {
	Key           string    `json:"key"`
	Kind          string    `json:"kind"`
	User          string    `json:"user"`
	UserID        string    `json:"user_id"`
	Status        string    `json:"status"`
	Body          string    `json:"body"`
	Attempts      int       `json:"attempts"`
	Error         string    `json:"error"`
	CreatedAt     time.Time `json:"created_at"`
	NextAttemptAt time.Time `json:"next_attempt_at"`
	Clicked       bool      `json:"clicked"`
	Converted     bool      `json:"converted"`
}
type NotificationMetrics struct {
	Sent                 int `json:"sent"`
	Pending              int `json:"pending"`
	Failed               int `json:"failed"`
	Cancelled            int `json:"cancelled"`
	Clicked              int `json:"clicked"`
	Converted            int `json:"converted"`
	MarketingSubscribers int `json:"marketing_subscribers"`
}

func (r *Repository) NotificationMetrics(ctx context.Context) (NotificationMetrics, error) {
	var m NotificationMetrics
	err := r.db.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE delivered_at IS NOT NULL),count(*) FILTER(WHERE delivered_at IS NULL AND cancelled_at IS NULL AND failed_at IS NULL),count(*) FILTER(WHERE failed_at IS NOT NULL),count(*) FILTER(WHERE cancelled_at IS NOT NULL),count(*) FILTER(WHERE clicked_at IS NOT NULL),count(DISTINCT conversion_id),
 (SELECT count(*) FROM notification_preferences WHERE marketing AND marketing_consent_at IS NOT NULL)
	 FROM notification_outbox WHERE created_at>=NOW()-INTERVAL '30 days' AND kind<>'automation'`).Scan(&m.Sent, &m.Pending, &m.Failed, &m.Cancelled, &m.Clicked, &m.Converted, &m.MarketingSubscribers)
	if err != nil {
		return m, err
	}
	var quotaSent, quotaPending, quotaCancelled int
	err = r.db.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE delivered_at IS NOT NULL),count(*) FILTER(WHERE delivered_at IS NULL AND cancelled_at IS NULL),count(*) FILTER(WHERE cancelled_at IS NOT NULL)
	 FROM quota_exhaustion_notifications WHERE original_due_at>=NOW()-INTERVAL '30 days'`).Scan(&quotaSent, &quotaPending, &quotaCancelled)
	if err != nil {
		return m, err
	}
	m.Sent += quotaSent
	m.Pending += quotaPending
	m.Cancelled += quotaCancelled
	// The R1 quota queue tracks delivery and cancellation, but not click,
	// conversion, or provider failure details. Keep those metrics sourced only
	// from the outbox that actually records them.
	return m, err
}
func (r *Repository) NotificationHistory(ctx context.Context, status, kind string, page int) ([]NotificationHistoryItem, error) {
	rows, err := r.db.QueryContext(ctx, `WITH history AS (
 SELECT n.event_key,n.kind,n.user_id,n.body,n.attempts,n.last_error,n.created_at,n.next_attempt_at,n.clicked_at IS NOT NULL AS clicked,n.conversion_id IS NOT NULL AS converted,
 CASE WHEN n.delivered_at IS NOT NULL THEN 'sent' WHEN n.cancelled_at IS NOT NULL THEN 'cancelled' WHEN n.failed_at IS NOT NULL THEN 'failed' ELSE 'pending' END AS status FROM notification_outbox n
 UNION ALL
 SELECT 'quota:'||n.identity_id||':'||n.identity_epoch||':'||n.quota_generation,'bypass_exhausted',n.user_id,'Трафик для серверов «Обход» закончился',n.attempts,'',n.original_due_at,n.next_attempt_at,FALSE,FALSE,CASE WHEN n.delivered_at IS NOT NULL THEN 'sent' WHEN n.cancelled_at IS NOT NULL THEN 'cancelled' ELSE 'pending' END FROM quota_exhaustion_notifications n)
 SELECT h.event_key,h.kind,h.user_id::text,COALESCE(NULLIF(u.tg_username,''),u.email,u.serial_id::text),h.body,h.attempts,h.last_error,h.created_at,h.next_attempt_at,h.clicked,h.converted,h.status
 FROM history h JOIN users u ON u.id=h.user_id WHERE ($1='' OR h.status=$1) AND ($2='' OR h.kind=$2)
 ORDER BY h.created_at DESC,h.event_key DESC LIMIT 51 OFFSET $3`, status, kind, (page-1)*50)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotificationHistoryItem{}
	for rows.Next() {
		var n NotificationHistoryItem
		if err = rows.Scan(&n.Key, &n.Kind, &n.UserID, &n.User, &n.Body, &n.Attempts, &n.Error, &n.CreatedAt, &n.NextAttemptAt, &n.Clicked, &n.Converted, &n.Status); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
