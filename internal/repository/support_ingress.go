package repository

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	"strconv"
	"strings"
	"time"
)

var ErrSupportRate = fmt.Errorf("support actor rate exceeded")

// ReserveSupportIngress uses a trusted, canonical principal and UTC day/minute.
// The same user UUID is used by Web and Telegram, including unpaid bot users.
// Both ledgers commit atomically; rejected requests cannot overflow counters.
func (r *Repository) ReserveSupportIngress(ctx context.Context, actor string, size, limit int64, now time.Time) error {
	if size < 0 || limit <= 0 || size > limit || now.IsZero() {
		return ErrSupportUploadQuota
	}
	var user uuid.UUID
	var err error
	staff := strings.HasPrefix(actor, "admin:")
	if staff {
		n, e := strconv.Atoi(strings.TrimPrefix(actor, "admin:"))
		if e != nil || n <= 0 || actor != "admin:"+strconv.Itoa(n) {
			return fmt.Errorf("invalid support actor")
		}
	} else {
		user, err = uuid.Parse(strings.TrimPrefix(actor, "user:"))
		if err != nil || user == uuid.Nil || actor != "user:"+user.String() {
			return fmt.Errorf("invalid support actor")
		}
	}
	now = now.UTC()
	day := now.Format("2006-01-02")
	window := now.Truncate(time.Minute)
	return r.WithTx(ctx, func(tx *Repository) error {
		if !staff && size > 0 {
			if e := tx.ReserveSupportUploadAt(ctx, user, size, limit, now); e != nil {
				return e
			}
		}
		charge := int64(0)
		if staff {
			charge = size
		}
		result, e := tx.db.ExecContext(ctx, `INSERT INTO support_ingress_usage(actor_key,day,staff_bytes,window_start,requests)
   VALUES($1,$2::date,$3,$4,1)
   ON CONFLICT(actor_key,day) DO UPDATE SET
   staff_bytes=support_ingress_usage.staff_bytes+EXCLUDED.staff_bytes,
   window_start=GREATEST(support_ingress_usage.window_start,EXCLUDED.window_start),
   requests=CASE WHEN support_ingress_usage.window_start<EXCLUDED.window_start THEN 1 ELSE support_ingress_usage.requests+1 END
   WHERE support_ingress_usage.staff_bytes <= $5::bigint-EXCLUDED.staff_bytes
   AND (support_ingress_usage.window_start<EXCLUDED.window_start OR support_ingress_usage.requests<15)`, actor, day, charge, window, limit)
		if e != nil {
			return e
		}
		n, e := result.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return ErrSupportRate
		}
		return nil
	})
}
