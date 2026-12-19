package v1candidate

import (
	"context"
	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/traffic"
	"time"
)

type ExhaustionQueue struct {
	quota                  *QuotaStore
	worker                 string
	lease, retry, maxRetry time.Duration
}

func NewExhaustionQueue(s *QuotaStore, worker string, lease, retry, maxRetry time.Duration) (*ExhaustionQueue, error) {
	if s == nil || !safeEvidenceRef.MatchString(worker) || lease <= 0 || lease > 10*time.Minute || retry <= 0 || maxRetry < retry || maxRetry > 24*time.Hour || lease%time.Microsecond != 0 || retry%time.Microsecond != 0 || maxRetry%time.Microsecond != 0 {
		return nil, ErrCounterProof
	}
	return &ExhaustionQueue{s, worker, lease, retry, maxRetry}, nil
}
func (s *ExhaustionQueue) OwnsQueue(q *VPNQueue) bool {
	return s != nil && q != nil && s.quota.a == q.periods
}
func (s *ExhaustionQueue) LeaseDuration() time.Duration               { return s.lease }
func (s *ExhaustionQueue) Now(ctx context.Context) (time.Time, error) { return s.quota.a.readTime(ctx) }
func (s *ExhaustionQueue) authorize(ctx context.Context) error {
	p := actor.FromContext(ctx)
	if p.Kind != actor.Worker || p.Channel != actor.Job || p.ID != s.worker || p.AccountID != "" {
		return actor.ErrForbidden
	}
	return nil
}

// One short transaction claims a bounded batch. No owner lock is acquired after
// notice locks (accounting takes owner before notice); no connection survives it.
func (s *ExhaustionQueue) Claim(ctx context.Context, limit int) ([]traffic.ExhaustionNotice, error) {
	if err := s.authorize(ctx); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 100 {
		return nil, ErrCounterProof
	}
	tx, err := s.quota.a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now, err := s.quota.a.transactionTime(ctx, tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `WITH due AS (SELECT n.identity_id,n.identity_epoch,n.quota_generation FROM quota_exhaustion_notifications n JOIN security_recovery_state s ON s.singleton AND NOT s.recovery_hold AND s.restore_epoch=n.restore_epoch WHERE n.delivered_at IS NULL AND n.cancelled_at IS NULL AND n.next_attempt_at<=$1 AND (n.lease_until IS NULL OR n.lease_until<=$1) ORDER BY n.original_due_at,n.identity_id LIMIT $2 FOR UPDATE OF n SKIP LOCKED) UPDATE quota_exhaustion_notifications n SET lease_token=$3,lease_until=$4,attempts=n.attempts+1 FROM due d WHERE n.identity_id=d.identity_id AND n.identity_epoch=d.identity_epoch AND n.quota_generation=d.quota_generation RETURNING n.user_id,n.identity_id,n.restore_epoch,n.identity_epoch,n.quota_generation,n.credited_bytes,n.attempts,n.original_due_at,n.lease_token,n.lease_until`, now, limit, uuid.NewString(), now.Add(s.lease))
	if err != nil {
		return nil, err
	}
	out := []traffic.ExhaustionNotice{}
	for rows.Next() {
		var n traffic.ExhaustionNotice
		if err = rows.Scan(&n.OwnerID, &n.IdentityID, &n.RestoreEpoch, &n.IdentityEpoch, &n.Generation, &n.Credited, &n.Attempts, &n.OriginalDueAt, &n.Lease, &n.LeaseUntil); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, n)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
func (s *ExhaustionQueue) Current(ctx context.Context, n traffic.ExhaustionNotice) (bool, error) {
	if err := s.authorize(ctx); err != nil {
		return false, err
	}
	now, err := s.Now(ctx)
	if err != nil {
		return false, err
	}
	var hold bool
	if err = s.quota.a.db.QueryRowContext(ctx, `SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&hold); err != nil {
		return false, err
	}
	if hold {
		return false, ErrVPNUnavailable
	}
	var current bool
	err = s.quota.a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM quota_exhaustion_notifications n JOIN users u ON u.id=n.user_id JOIN bypass_accounts a ON a.user_id=u.id JOIN remote_identities r ON r.id=a.remote_identity AND r.user_id=u.id JOIN security_recovery_state s ON s.singleton WHERE n.user_id=$1 AND n.identity_id=$2 AND n.identity_epoch=$3 AND n.quota_generation=$4 AND n.lease_token=$5 AND n.lease_until>$6 AND n.delivered_at IS NULL AND n.cancelled_at IS NULL AND u.access_state='enabled' AND a.remote_identity=n.identity_id AND a.counter_epoch=n.identity_epoch AND a.quota_generation=n.quota_generation AND a.credited_bytes=n.credited_bytes AND a.credited_bytes=a.billable_used_bytes AND r.state='current' AND NOT s.recovery_hold AND s.restore_epoch=n.restore_epoch)`, n.OwnerID, n.IdentityID, n.IdentityEpoch, n.Generation, n.Lease, now).Scan(&current)
	if err != nil || !current {
		return current, err
	}
	var ready bool
	err = s.quota.a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM vpn_projection p JOIN vpn_write_attempts w ON w.id=p.last_attempt_id JOIN bypass_accounts a ON a.remote_identity=p.identity_id WHERE p.identity_id=$1 AND p.phase='terminal' AND p.desired_generation=p.applied_generation AND w.phase='terminal' AND w.restore_epoch=$2 AND w.identity_epoch=$3 AND p.desired->'native'->>'enabled'='false' AND p.applied_proof->>'readback_known'='true' AND a.applied_state<>'unknown')`, n.IdentityID, n.RestoreEpoch, n.IdentityEpoch).Scan(&ready)
	if err != nil {
		return false, err
	}
	if !ready {
		return false, ErrVPNTerminal
	}
	return true, nil
}

// Lease token+deadline fences stale completion after restart/reclaim. Delivery
// is at-least-once: lost network acknowledgement may repeat a notice, never money.
func (s *ExhaustionQueue) Finish(ctx context.Context, n traffic.ExhaustionNotice, delivered, cancelled bool, notBefore time.Time) error {
	if err := s.authorize(ctx); err != nil {
		return err
	}
	if delivered && cancelled {
		return ErrCounterProof
	}
	tx, err := s.quota.a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now, err := s.quota.a.transactionTime(ctx, tx)
	if err != nil {
		return err
	}
	delay := s.retry
	for i := int64(1); i < n.Attempts && delay < s.maxRetry; i++ {
		if delay > s.maxRetry/2 {
			delay = s.maxRetry
		} else {
			delay *= 2
		}
	}
	next := now.Add(delay)
	if notBefore.After(next) {
		next = notBefore
	}
	result, err := tx.ExecContext(ctx, `UPDATE quota_exhaustion_notifications SET delivered_at=CASE WHEN $6 THEN $8 ELSE delivered_at END,cancelled_at=CASE WHEN $7 THEN $8 ELSE cancelled_at END,lease_token=NULL,lease_until=NULL,next_attempt_at=$9 WHERE user_id=$1 AND identity_id=$2 AND identity_epoch=$3 AND quota_generation=$4 AND lease_token=$5 AND lease_until>$8 AND delivered_at IS NULL AND cancelled_at IS NULL`, n.OwnerID, n.IdentityID, n.IdentityEpoch, n.Generation, n.Lease, delivered, cancelled, now, next)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrVPNStale
	}
	return tx.Commit()
}
