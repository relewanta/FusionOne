package v1candidate

import (
	"context"
	"database/sql"
	"time"
)

// RuntimeMetrics is private server telemetry, not an entitlement/readiness API.
// No account, order, remote identity, session, URL or free-form label is exposed.
// Backup/disk/external delivery are deliberately absent until real sources bind.
type RuntimeMetrics struct {
	PaidUnapplied              int64
	PaidOldestSeconds          float64
	DueAccounts                int64
	DueOldestSeconds           float64
	RemoteUnknown              int64
	RemoteUnknownOldestSeconds float64
	SecurityRecoveryHold       bool
	SalesPausedScopes          int64
	CheckoutInFlight           int64
	PoolInUse, PoolMax         int
}

// ReadOperationalMetrics uses the queue's canonical primary and explicit clock.
// It remains readable during recovery hold and never releases or changes policy.
// The eventual HTTP adapter must require the dedicated private metrics authority.
func (q *VPNQueue) ReadOperationalMetrics(ctx context.Context) (RuntimeMetrics, error) {
	var out RuntimeMetrics
	if q == nil || q.periods == nil || q.periods.db == nil || q.periods.now == nil {
		return out, ErrVPNUnavailable
	}
	now := q.periods.now().UTC()
	if now.IsZero() {
		return out, ErrVPNUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tx, err := q.periods.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var scopes int64
	err = tx.QueryRowContext(ctx, `WITH paid AS (
 SELECT count(*) n,COALESCE(GREATEST(0,EXTRACT(EPOCH FROM $1::timestamptz-min(COALESCE(f.payment_confirmed_at,f.paid_at)))),0) age
 FROM financial_events f JOIN orders o ON o.id=f.order_id WHERE f.kind='paid' AND o.status NOT IN ('fulfilled','purchased_scheduled','refunded')
), due AS (
 SELECT count(*) n,COALESCE(GREATEST(0,EXTRACT(EPOCH FROM $1::timestamptz-min(due_at))),0) age
 FROM account_entitlement_projection WHERE next_transition_at <= $1
), remote AS (
 SELECT count(*) n,COALESCE(GREATEST(0,EXTRACT(EPOCH FROM $1::timestamptz-min(started_at))),0) age FROM vpn_write_attempts WHERE phase='unknown'
)
SELECT paid.n,paid.age,due.n,due.age,remote.n,remote.age,s.recovery_hold,
 (SELECT count(*) FROM sales_policy WHERE mode<>'open'),
 (SELECT count(DISTINCT p.id) FROM payment_attempts p JOIN admin_audit a ON a.safe_diff->>'AttemptID'=p.id::text WHERE a.action='sales_create_admitted' AND p.state IN ('creating','unknown')),
 (SELECT count(*) FROM sales_policy)
FROM paid CROSS JOIN due CROSS JOIN remote CROSS JOIN security_recovery_state s WHERE s.singleton`, now).Scan(&out.PaidUnapplied, &out.PaidOldestSeconds, &out.DueAccounts, &out.DueOldestSeconds, &out.RemoteUnknown, &out.RemoteUnknownOldestSeconds, &out.SecurityRecoveryHold, &out.SalesPausedScopes, &out.CheckoutInFlight, &scopes)
	if err != nil {
		return RuntimeMetrics{}, err
	}
	if scopes != 4 {
		return RuntimeMetrics{}, ErrSalesRevision
	}
	if err = tx.Commit(); err != nil {
		return RuntimeMetrics{}, err
	}
	pool := q.periods.db.Stats()
	out.PoolInUse = pool.InUse
	out.PoolMax = pool.MaxOpenConnections
	return out, nil
}
