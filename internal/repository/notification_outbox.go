package repository

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
	"time"
)

type Delivery struct {
	Key    string
	UserID uuid.UUID
	Body   string
	Lease  string
}

func (r *Repository) ClaimDelivery(ctx context.Context) (*Delivery, error) {
	n := &Delivery{Lease: uuid.NewString()}
	err := r.db.QueryRowContext(ctx, `WITH candidate AS (SELECT event_key FROM notification_outbox WHERE kind='automation' AND delivered_at IS NULL AND cancelled_at IS NULL AND failed_at IS NULL AND next_attempt_at<=NOW() ORDER BY next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED) UPDATE notification_outbox n SET lease=$1,next_attempt_at=NOW()+INTERVAL '2 minutes',attempts=attempts+1 FROM candidate c WHERE n.event_key=c.event_key RETURNING n.event_key,n.user_id,n.body`, n.Lease).Scan(&n.Key, &n.UserID, &n.Body)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return n, err
}
func (r *Repository) FinishDelivery(ctx context.Context, n *Delivery, delivered bool) error {
	_, err := r.db.ExecContext(ctx, `UPDATE notification_outbox SET delivered_at=CASE WHEN $3 THEN NOW() ELSE NULL END,lease='',next_attempt_at=NOW()+LEAST(3600,30*POWER(2,LEAST(attempts,7))) * INTERVAL '1 second' WHERE event_key=$1 AND lease=$2`, n.Key, n.Lease, delivered)
	return err
}
func (r *Repository) QueueNotification(ctx context.Context, key string, user uuid.UUID, body string) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO notification_outbox(event_key,user_id,body) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, key, user, body)
	return err
}
func (r *Repository) CancelAutomationNotification(ctx context.Context, n *Delivery) error {
	_, err := r.db.ExecContext(ctx, `UPDATE notification_outbox SET cancelled_at=NOW(),lease='',last_error='Предложения отключены пользователем' WHERE event_key=$1 AND lease=$2`, n.Key, n.Lease)
	return err
}
func (r *Repository) DeferAutomationNotification(ctx context.Context, n *Delivery, next time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE notification_outbox SET lease='',next_attempt_at=$3 WHERE event_key=$1 AND lease=$2`, n.Key, n.Lease, next)
	return err
}
