package v1candidate

import (
	"context"
	"errors"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

// PaidApplicationWorker consumes existing durable jobs, without provider I/O or
// native success claims. Allocators serialize/recheck each owner and paid source;
// concurrent workers/restarts reuse the same immutable source exactly once.
type PaidApplicationWorker struct {
	a      *PeriodAllocator
	batch  int
	worker string
	quota  *QuotaStore
}

func NewPaidApplicationWorker(a *PeriodAllocator, batch int, worker string) (*PaidApplicationWorker, error) {
	if a == nil || batch < 1 || batch > 100 || !safeEvidenceRef.MatchString(worker) {
		return nil, orderdraft.ErrInvalid
	}
	return &PaidApplicationWorker{a: a, batch: batch, worker: worker}, nil
}

// WithQuota binds the existing paid-credit ledger to this exact allocator.
// It enables no native quota or counter assumptions. The returned worker is
// immutable after construction and may be shared by concurrent ticks.
func (w *PaidApplicationWorker) WithQuota(q *QuotaStore) (*PaidApplicationWorker, error) {
	if w == nil || q == nil || q.a != w.a {
		return nil, ErrQuotaLedger
	}
	bound := *w
	bound.quota = q
	return &bound, nil
}
func (w *PaidApplicationWorker) Run(ctx context.Context) error {
	if w == nil {
		return orderdraft.ErrInvalid
	}
	p := actor.FromContext(ctx)
	if p.Kind != actor.Worker || p.Channel != actor.Job || p.ID != w.worker || p.AccountID != "" {
		return actor.ErrForbidden
	}
	rows, err := w.a.db.QueryContext(ctx, `SELECT j.order_id,j.user_id,o.kind FROM fulfillment_jobs j JOIN orders o ON o.id=j.order_id AND o.user_id=j.user_id WHERE j.state='pending' AND (o.kind IN ('ordinary_period','device_extension') OR ($2 AND o.kind='bypass_pack')) ORDER BY j.created_at,j.order_id LIMIT $1`, w.batch, w.quota != nil)
	if err != nil {
		return err
	}
	type job struct{ order, owner, kind string }
	jobs := []job{}
	for rows.Next() {
		var j job
		if err = rows.Scan(&j.order, &j.owner, &j.kind); err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, j)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var pending error
	for _, j := range jobs {
		if err = ctx.Err(); err != nil {
			return errors.Join(pending, err)
		}
		switch j.kind {
		case "ordinary_period":
			_, err = w.a.AllocatePaid(ctx, j.order, j.owner)
		case "device_extension":
			_, err = w.a.ApplyAddon(ctx, j.order, j.owner)
		case "bypass_pack":
			_, err = w.quota.GrantPaid(ctx, j.order, j.owner)
		default:
			err = orderdraft.ErrInvalid
		}
		pending = errors.Join(pending, err)
	}
	return pending
}
