package v1candidate

import (
	"context"
	"errors"
	"sync"
	"time"

	"remnawave-fusion/internal/domain/actor"
)

var ErrQuotaCollect = errors.New("quota_collection_incomplete")

type QuotaSweepResult struct {
	Attempted, Applied, Failed int
	More                       bool
}
type QuotaCollector struct {
	sampler  *QuotaSampler
	interval time.Duration
	batch    int
	mu       sync.Mutex
	cursor   string
}

// No goroutine/startup side effect. Actual capacity, telemetry freshness and
// 60s physical stop remain measured gates; a 10s timer is not their proof.
// Approval must enforce the shared server read budget across collector replicas.
func NewQuotaCollector(s *QuotaSampler, interval time.Duration, batch int) (*QuotaCollector, error) {
	if s == nil || interval <= 0 || interval > QuotaPollTarget || interval%time.Microsecond != 0 || s.timeout > interval || batch < 1 || batch > 128 {
		return nil, ErrCounterProof
	}
	return &QuotaCollector{sampler: s, interval: interval, batch: batch}, nil
}
func (c *QuotaCollector) Sweep(ctx context.Context) (QuotaSweepResult, error) {
	var result QuotaSweepResult
	p := actor.FromContext(ctx)
	if p.Kind != actor.Worker || p.Channel != actor.Job || p.ID != c.sampler.worker || p.AccountID != "" {
		return result, actor.ErrForbidden
	}
	if !c.mu.TryLock() {
		return result, ErrVPNBusy
	}
	defer c.mu.Unlock()
	tx, err := c.sampler.store.a.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	now, err := c.sampler.store.a.transactionTime(ctx, tx)
	if err != nil {
		return result, err
	}
	// Keyset progress prevents a failing account from starving later accounts.
	// Cursor loss on restart may repeat reads; source accounting is still SQL-once.
	selectOwners := func(cursor string) ([]string, error) {
		rows, e := tx.QueryContext(ctx, `SELECT a.user_id::text FROM bypass_accounts a JOIN remote_identities r ON r.id=a.remote_identity AND r.user_id=a.user_id WHERE r.state='current' AND a.quota_generation>0 AND NOT a.generation_closed AND a.applied_state<>'unknown' AND (a.last_observed_at IS NULL OR a.last_observed_at<=$1) AND a.user_id::text>$2 ORDER BY a.user_id::text LIMIT $3`, now.Add(-c.interval), cursor, c.batch+1)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		ids := []string{}
		for rows.Next() {
			var id string
			if e = rows.Scan(&id); e != nil {
				return nil, e
			}
			ids = append(ids, id)
		}
		return ids, rows.Err()
	}
	ids, err := selectOwners(c.cursor)
	if err != nil {
		return result, err
	}
	if len(ids) == 0 && c.cursor != "" {
		c.cursor = ""
		ids, err = selectOwners("")
		if err != nil {
			return result, err
		}
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	result.More = len(ids) > c.batch
	if result.More {
		ids = ids[:c.batch]
	}
	for _, owner := range ids {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		c.cursor = owner
		result.Attempted++
		scoped := p
		scoped.AccountID = owner
		if _, err = c.sampler.Poll(actor.WithContext(ctx, scoped), owner); err != nil {
			result.Failed++
		} else {
			result.Applied++
		}
	}
	if result.Failed > 0 {
		return result, ErrQuotaCollect
	}
	return result, nil
}

// Run is explicitly invoked by the serving supervisor with a global worker
// principal; it never starts production main/bots or mutates Native directly.
// One bounded batch at a time, next page immediately, retry on the next tick.
// Report contains counts only. Physical SLO/backlog must be observed separately.
func (c *QuotaCollector) Run(ctx context.Context, report func(QuotaSweepResult)) error {
	timer := time.NewTicker(c.interval)
	defer timer.Stop()
	for {
		result, err := c.Sweep(ctx)
		if report != nil {
			report(result)
		}
		if err != nil && !errors.Is(err, ErrQuotaCollect) && !errors.Is(err, ErrVPNBusy) {
			return err
		}
		if result.More {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
}
