package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"remnawave-fusion/internal/domain/orderdraft"
)

// Bound once at server startup. All source mutations and the same VPN queue
// then use PostgreSQL time, never a client timestamp/process-clock override.
type TransitionProcessor struct {
	a     *PeriodAllocator
	clock func(context.Context, *sql.Tx) (time.Time, error)
}
type TransitionResult struct {
	OwnerID                   string
	OriginalDueAt, ComputedAt time.Time
	Generation                int64
}

const maxNativeDispatchConcurrency = 32

func NewTransitionProcessor(a *PeriodAllocator) (*TransitionProcessor, error) {
	if a == nil || a.db == nil || a.now == nil || a.txClock != nil {
		return nil, orderdraft.ErrInvalid
	}
	p := &TransitionProcessor{a: a, clock: func(ctx context.Context, tx *sql.Tx) (time.Time, error) {
		var at time.Time
		err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&at)
		return at, err
	}}
	a.txClock = func(ctx context.Context, tx *sql.Tx) (time.Time, error) { return p.clock(ctx, tx) }
	return p, nil
}
func (a *PeriodAllocator) transactionTime(ctx context.Context, tx *sql.Tx) (time.Time, error) {
	var at time.Time
	var err error
	if a.txClock != nil {
		at, err = a.txClock(ctx, tx)
	} else {
		at = a.now()
	}
	if err != nil {
		return at, err
	}
	at = at.Round(0).UTC()
	if at.IsZero() || at.Year() < 1 || at.Year() > 9999 || at.Nanosecond()%1000 != 0 {
		return at, orderdraft.ErrInvalid
	}
	return at, nil
}
func (a *PeriodAllocator) readTime(ctx context.Context) (time.Time, error) {
	if a.txClock == nil {
		return a.transactionTime(ctx, nil)
	}
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return time.Time{}, err
	}
	defer tx.Rollback()
	return a.transactionTime(ctx, tx)
}
func (p *TransitionProcessor) OwnsQueue(q *VPNQueue) bool {
	return p != nil && q != nil && q.periods == p.a
}

// Per-owner transactions, existing users lock first, SKIP LOCKED: multiple
// workers share the PG cursor without Redis locks or a second durable queue.
func (p *TransitionProcessor) ScanDue(ctx context.Context, limit int) ([]TransitionResult, error) {
	out := []TransitionResult{}
	if limit <= 0 || limit > 100 {
		return out, orderdraft.ErrInvalid
	}
	for len(out) < limit {
		tx, err := p.a.db.BeginTx(ctx, nil)
		if err != nil {
			return out, err
		}
		at, err := p.a.transactionTime(ctx, tx)
		if err != nil {
			tx.Rollback()
			return out, err
		}
		var owner, state string
		var original time.Time
		err = tx.QueryRowContext(ctx, `SELECT u.id,u.access_state,p.next_transition_at FROM users u JOIN account_entitlement_projection p ON p.user_id=u.id WHERE p.next_transition_at<=$1 ORDER BY p.next_transition_at,u.id LIMIT 1 FOR UPDATE OF u SKIP LOCKED`, at).Scan(&owner, &state, &original)
		if errors.Is(err, sql.ErrNoRows) {
			tx.Rollback()
			break
		}
		if err != nil {
			tx.Rollback()
			return out, err
		}
		// Reload under the acquired owner fence: another source transaction may
		// have advanced the cursor between this statement's snapshot and its lock.
		var latest sql.NullTime
		err = tx.QueryRowContext(ctx, `SELECT next_transition_at FROM account_entitlement_projection WHERE user_id=$1 FOR UPDATE`, owner).Scan(&latest)
		if err != nil {
			tx.Rollback()
			return out, err
		}
		if !latest.Valid || latest.Time.After(at) {
			tx.Rollback()
			continue
		}
		if err = tx.QueryRowContext(ctx, `SELECT access_state FROM users WHERE id=$1`, owner).Scan(&state); err != nil {
			tx.Rollback()
			return out, err
		}
		original = latest.Time.UTC()
		v, err := p.a.refresh(ctx, tx, owner, state, at)
		if err != nil {
			tx.Rollback()
			return out, err
		}
		if err = tx.Commit(); err != nil {
			return out, err
		}
		out = append(out, TransitionResult{OwnerID: owner, OriginalDueAt: original, ComputedAt: at, Generation: v.Generation})
	}
	return out, nil
}

// Startup and periodic ticks run this SAME bounded path; no process timer is
// the source of truth. More means possibly due work remains, not a ready claim.
func (p *TransitionProcessor) CatchUp(ctx context.Context, batch, maxBatches int) ([]TransitionResult, bool, error) {
	out := []TransitionResult{}
	if maxBatches <= 0 || maxBatches > 100 {
		return out, false, orderdraft.ErrInvalid
	}
	for i := 0; i < maxBatches; i++ {
		rows, err := p.ScanDue(ctx, batch)
		out = append(out, rows...)
		if err != nil {
			return out, false, err
		}
		if len(rows) < batch {
			return out, false, nil
		}
	}
	return out, true, nil
}
func (p *TransitionProcessor) Advance(ctx context.Context, q *VPNQueue, batch, maxBatches int) error {
	if !p.OwnsQueue(q) {
		return orderdraft.ErrInvalid
	}
	if _, _, err := p.CatchUp(ctx, batch, maxBatches); err != nil {
		return err
	}
	ids, err := q.Due(ctx, 100)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	// Bounded parallel dispatch lets startup catch-up drain native backlog
	// within its measured RPS budget. PostgreSQL still claims each identity
	// independently before any network operation begins.
	workers := min(maxNativeDispatchConcurrency, len(ids))
	jobs := make(chan string, len(ids))
	failures := make(chan error, len(ids))
	for _, identity := range ids {
		jobs <- identity
	}
	close(jobs)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for identity := range jobs {
				_, writeErr := q.RunOnce(ctx, identity)
				if writeErr != nil && !errors.Is(writeErr, ErrVPNBudget) && !errors.Is(writeErr, ErrVPNBusy) && !errors.Is(writeErr, ErrVPNUnknown) && !errors.Is(writeErr, ErrVPNUnavailable) {
					failures <- writeErr
				}
			}
		}()
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		return failure
	}
	return nil
}
