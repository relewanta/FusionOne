package v1candidate

import (
	"context"
	"errors"
	"time"

	"remnawave-fusion/internal/domain/actor"
)

var ErrRecoveryPending = errors.New("native_recovery_remains_pending")

type RecoveryPolicy struct {
	Batch, MaxBatches       int
	Timeout, AttemptTimeout time.Duration
}
type RecoveryApproval func(context.Context, string) error
type RecoveryStats struct {
	Transitions, Attempted, Applied, Deferred int
	More                                      bool
}
type RecoveryWorker struct {
	transitions *TransitionProcessor
	queue       *VPNQueue
	policy      RecoveryPolicy
	worker      string
	approve     RecoveryApproval
}

func NewRecoveryWorker(p *TransitionProcessor, q *VPNQueue, worker string, policy RecoveryPolicy, approve RecoveryApproval) (*RecoveryWorker, error) {
	if p == nil || !p.OwnsQueue(q) || !safeEvidenceRef.MatchString(worker) || policy.Batch < 1 || policy.Batch > 100 || policy.MaxBatches < 1 || policy.MaxBatches > 100 || policy.Timeout <= 0 || policy.Timeout > 5*time.Minute || policy.AttemptTimeout <= 0 || policy.AttemptTimeout > policy.Timeout || approve == nil {
		return nil, ErrVPNUnavailable
	}
	return &RecoveryWorker{p, q, policy, worker, approve}, nil
}
func (w *RecoveryWorker) OwnsQueue(q *VPNQueue) bool { return w != nil && w.queue == q }

// Tick is a startup-bound scheduler entry, never an HTTP/user action.
func (w *RecoveryWorker) Tick(ctx context.Context) error {
	ctx = actor.WithContext(ctx, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: w.worker})
	_, err := w.Run(ctx)
	return err
}

// Source catch-up commits BEFORE network work; native claims stay per owner and
// just-in-time, preserving the existing one-outstanding-write protocol/leases.
// Admission enforces the actual shared RPS/cost budget, never an invented rate.
func (w *RecoveryWorker) Run(ctx context.Context) (RecoveryStats, error) {
	var out RecoveryStats
	p := actor.FromContext(ctx)
	if p.Kind != actor.Worker || p.Channel != actor.Job || p.ID != w.worker || p.AccountID != "" {
		return out, actor.ErrForbidden
	}
	ctx, cancel := context.WithTimeout(ctx, w.policy.Timeout)
	defer cancel()
	local, more, err := w.transitions.CatchUp(ctx, w.policy.Batch, w.policy.MaxBatches)
	out.Transitions = len(local)
	out.More = more
	if err != nil {
		return out, err
	}
	cutoff, err := w.queue.periods.readTime(ctx)
	if err != nil {
		return out, err
	}
	visited := []string{}
	for batch := 0; batch < w.policy.MaxBatches; batch++ {
		ids, e := w.queue.dueAtExcluded(ctx, cutoff, w.policy.Batch, visited)
		if e != nil {
			return out, e
		}
		for _, id := range ids {
			if e = ctx.Err(); e != nil {
				return out, e
			}
			visited = append(visited, id)
			attempt, stop := context.WithTimeout(ctx, w.policy.AttemptTimeout)
			e = w.approve(attempt, id)
			if e == nil {
				var applied bool
				out.Attempted++
				applied, e = w.queue.RunOnce(attempt, id)
				if applied {
					out.Applied++
				}
			}
			stop()
			if e != nil {
				out.Deferred++
			}
		}
		if len(ids) < w.policy.Batch {
			break
		}
		if batch == w.policy.MaxBatches-1 {
			pending, e := w.queue.dueAtExcluded(ctx, cutoff, 1, visited)
			if e != nil {
				return out, e
			}
			out.More = out.More || len(pending) > 0
		}
	}
	pending, e := w.queue.dueAtExcluded(ctx, cutoff, 1, []string{})
	if e != nil {
		return out, e
	}
	out.More = out.More || len(pending) > 0
	if out.Deferred > 0 || out.More {
		return out, ErrRecoveryPending
	}
	return out, nil
}
