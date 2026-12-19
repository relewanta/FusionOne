package repository

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"time"
)

var ErrActivityPolicy = errors.New("activity_retention_policy_required")

// Every collected row carries its own explicit expiry. Removing/changing the
// deployment config cannot silently prolong previously collected activity.
func (r *Repository) PurgeExpiredActivity(ctx context.Context, now time.Time) (int64, error) {
	if now.IsZero() {
		return 0, ErrActivityPolicy
	}
	result, e := r.db.ExecContext(ctx, `WITH expired AS (SELECT id FROM users WHERE activity_expires_at<=$1 ORDER BY activity_expires_at,id LIMIT 1000 FOR UPDATE SKIP LOCKED) UPDATE users u SET last_seen_at=NULL,activity_expires_at=NULL FROM expired e WHERE u.id=e.id`, now.UTC())
	if e != nil {
		return 0, e
	}
	return result.RowsAffected()
}

// RecordDeliveryState never mutates account access or paid rights.
func (r *Repository) RecordDeliveryState(ctx context.Context, user uuid.UUID, channel, value string) error {
	if (channel != "telegram" && channel != "email") || (value != "unknown" && value != "available" && value != "unreachable") {
		return errors.New("delivery_state_invalid")
	}
	_, e := r.db.ExecContext(ctx, `INSERT INTO user_delivery_state(user_id,channel,state) VALUES($1,$2,$3) ON CONFLICT(user_id,channel) DO UPDATE SET state=EXCLUDED.state,checked_at=NOW()`, user, channel, value)
	return e
}
