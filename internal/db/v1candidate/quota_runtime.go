package v1candidate

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"sync"
	"time"

	"remnawave-fusion/internal/domain/actor"
)

const QuotaRuntimeWorker = "canonical-stock-quota"

// Bounded serving integration of the existing ledger/queue. No provider call
// holds an account transaction; each application rechecks its exact scope.
// Closed counters that disagree with the recorded boundary never open again.
type QuotaRuntime struct {
	store  *QuotaStore
	queue  *VPNQueue
	read   QuotaCounterReader
	mu     sync.Mutex
	cursor string
}

func NewQuotaRuntime(s *QuotaStore, q *VPNQueue, read QuotaCounterReader) (*QuotaRuntime, error) {
	if s == nil || q == nil || s.a != q.periods || s.counter == nil || len(s.squads) == 0 || read == nil {
		return nil, ErrCounterProof
	}
	return &QuotaRuntime{store: s, queue: q, read: read}, nil
}
func (w *QuotaRuntime) OwnsQueue(q *VPNQueue) bool { return w != nil && w.queue == q }
func (w *QuotaRuntime) Run(ctx context.Context) error {
	p := actor.FromContext(ctx)
	if p.Kind != actor.Worker || p.Channel != actor.Job || p.ID != QuotaRuntimeWorker || p.AccountID != "" {
		return actor.ErrForbidden
	}
	if !w.mu.TryLock() {
		return ErrVPNBusy
	}
	defer w.mu.Unlock()
	owners := func(cursor string) ([]string, error) {
		rows, err := w.store.a.db.QueryContext(ctx, `SELECT a.user_id::text FROM bypass_accounts a JOIN remote_identities r ON r.id=a.remote_identity AND r.user_id=a.user_id WHERE r.state='current' AND a.applied_state<>'unknown' AND a.credited_bytes>0 AND a.user_id::text>$1 ORDER BY a.user_id::text LIMIT 2`, cursor)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, rows.Err()
	}
	ids, err := owners(w.cursor)
	if err != nil {
		return err
	}
	if len(ids) == 0 && w.cursor != "" {
		w.cursor = ""
		ids, err = owners("")
		if err != nil {
			return err
		}
	}
	var pending error
	for _, owner := range ids {
		if err = ctx.Err(); err != nil {
			return errors.Join(pending, err)
		}
		w.cursor = owner
		pending = errors.Join(pending, w.step(ctx, owner))
	}
	return pending
}
func (w *QuotaRuntime) step(ctx context.Context, owner string) error {
	tx, state, _, now, err := w.store.a.begin(ctx, owner)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = w.store.a.refresh(ctx, tx, owner, state, now); err != nil {
		return err
	}
	c, err := readCounter(ctx, tx, owner)
	if err != nil {
		return err
	}
	scope, _, err := quotaScope(ctx, tx, owner, c)
	if err != nil {
		return err
	}
	var ref string
	if err = tx.QueryRowContext(ctx, `SELECT remote_ref FROM remote_identities WHERE id=$1 AND user_id=$2`, scope.IdentityID, owner).Scan(&ref); err != nil {
		return err
	}
	// Top-up must first pause the previous generation, using the durable queue.
	var topup bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM fulfillment_jobs j JOIN orders o ON o.id=j.order_id AND o.user_id=j.user_id WHERE j.user_id=$1 AND j.state='pending' AND o.kind='bypass_pack' AND o.status='paid')`, owner).Scan(&topup); err != nil {
		return err
	}
	if !c.Closed && topup {
		if err = w.store.a.quotaCloseTx(ctx, tx, owner, c.Generation, now); err != nil {
			return err
		}
		if _, err = w.store.a.refresh(ctx, tx, owner, state, now); err != nil {
			return err
		}
	}
	// Subscription expiry pauses native access without ending the accounting
	// generation. Stock telemetry can still deliver bytes used before expiry;
	// keep sampling those tails. An explicit account disable closes only after
	// its native disabled projection is observed.
	disabled := terminalDisabled(ctx, tx, scope.IdentityID, scope.RestoreEpoch)
	var closeRequested bool
	if state == "disabled" && disabled && !c.Closed {
		if err = w.store.a.quotaCloseTx(ctx, tx, owner, c.Generation, now); err != nil {
			return err
		}
		closeRequested = true
	} else {
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE action='quota_close_requested' AND safe_diff->>'identity_id'=$1 AND (safe_diff->>'generation')::bigint=$2)`, scope.IdentityID, c.Generation).Scan(&closeRequested); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Let the existing paid worker credit a pending top-up before reopening.
	if c.Closed && topup {
		return nil
	}
	call, cancel := context.WithTimeout(ctx, 2*time.Second)
	v, err := w.read(call, QuotaReadTarget{Scope: scope, RemoteRef: ref})
	callErr := call.Err()
	cancel()
	if err != nil || callErr != nil {
		// An unreadable counter pauses an open quota through the same durable
		// queue. It never invents a final sample or erases the existing debt.
		var closeErr error
		if !c.Closed {
			closeErr = w.store.RequestObservedCounterClose(ctx, scope)
		}
		return errors.Join(err, callErr, closeErr)
	}
	if v.QuotaCounterScope != scope {
		return ErrCounterStale
	}
	if c.Closed {
		remaining, e := c.Remaining()
		if e != nil {
			return e
		}
		if !disabled || remaining == 0 {
			return nil
		}
		if v.Sample.RawLifetime != c.RawHighwater || v.Sample.PeriodCounter != c.PeriodHighwater {
			return w.freezeClosedMismatch(ctx, v)
		}
		// Exact persisted baseline only. A new GET may not reclassify a late tail as
		// a different generation or reset it to zero; opening rejects any mismatch.
		_, err = w.store.OpenGeneration(ctx, v)
		if errors.Is(err, ErrQuotaBarrier) {
			return nil
		}
		return err
	}
	closing := closeRequested && disabled && v.NativeStatus == "DISABLED"
	_, err = w.store.ObserveCounter(ctx, v, closing)
	if err != nil {
		return err
	}
	if !closing && v.Sample.Limited {
		return w.store.RequestObservedCounterClose(ctx, scope)
	}
	return nil
}

// A disagreement with a recorded closed boundary cannot be healed by a later
// stale GET matching the old number. Preserve debt and stop automatic reopening.
func (w *QuotaRuntime) freezeClosedMismatch(ctx context.Context, v QuotaObservation) error {
	tx, state, _, now, err := w.store.a.begin(ctx, v.OwnerID)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := readCounter(ctx, tx, v.OwnerID)
	if err != nil {
		return err
	}
	scope, _, err := quotaScope(ctx, tx, v.OwnerID, current)
	if err != nil {
		return err
	}
	if scope != v.QuotaCounterScope || !current.Closed {
		return ErrCounterStale
	}
	if w.store.counter.VerifyCounter(scope, v, "sample") != nil {
		return ErrCounterProof
	}
	if v.Sample.RawLifetime == current.RawHighwater && v.Sample.PeriodCounter == current.PeriodHighwater {
		return ErrCounterStale
	}
	raw, _ := json.Marshal(map[string]string{"identity_id": v.IdentityID, "code": "closed_counter_mismatch", "reference": v.Reference})
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'closed_counter_mismatch','quota_resolution',$3,$4)`, uuid.NewString(), QuotaRuntimeWorker, string(raw), now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE bypass_accounts SET applied_state='unknown' WHERE user_id=$1`, v.OwnerID); err != nil {
		return err
	}
	if _, err = w.store.a.refresh(ctx, tx, v.OwnerID, state, now); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return ErrCounterStale
}
