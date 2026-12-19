package v1candidate

import (
	"context"
	"errors"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/traffic"
	"time"
)

// Internal server transport target, never a browser URL or printable credential.
type QuotaReadTarget struct {
	Scope     QuotaCounterScope
	RemoteRef string `json:"-"`
}

func (QuotaReadTarget) String() string     { return "[private quota target]" }
func (v QuotaReadTarget) GoString() string { return v.String() }

type QuotaReadApproval func(context.Context, QuotaCounterScope) error
type QuotaCounterReader func(context.Context, QuotaReadTarget) (QuotaObservation, error)
type QuotaSampler struct {
	store           *QuotaStore
	worker          string
	timeout, maxAge time.Duration
	approve         QuotaReadApproval
	read            QuotaCounterReader
}

// No implicit rate/cost/overshoot approval. The trusted approval callback checks
// the actual configured budget/capability before one bounded external read.
// Counter authenticity/NO_RESET/coherence is independently checked by the store.
func NewQuotaSampler(s *QuotaStore, worker string, timeout, maxAge time.Duration, approve QuotaReadApproval, read QuotaCounterReader) (*QuotaSampler, error) {
	if s == nil || s.counter == nil || !safeEvidenceRef.MatchString(worker) || timeout <= 0 || timeout > time.Minute || maxAge <= 0 || approve == nil || read == nil {
		return nil, ErrCounterProof
	}
	return &QuotaSampler{s, worker, timeout, maxAge, approve, read}, nil
}
func (s *QuotaSampler) Poll(ctx context.Context, owner string) (traffic.CounterState, error) {
	var zero traffic.CounterState
	p := actor.FromContext(ctx)
	if p.Kind != actor.Worker || p.Channel != actor.Job || p.ID != s.worker || p.AccountID != owner {
		return zero, actor.ErrForbidden
	}
	tx, _, _, _, err := s.store.a.begin(ctx, owner)
	if err != nil {
		return zero, err
	}
	c, err := readCounter(ctx, tx, owner)
	if err != nil {
		tx.Rollback()
		return zero, err
	}
	scope, _, err := quotaScope(ctx, tx, owner, c)
	if err != nil {
		tx.Rollback()
		return zero, err
	}
	var ref string
	err = tx.QueryRowContext(ctx, `SELECT remote_ref FROM remote_identities WHERE id=$1 AND user_id=$2`, scope.IdentityID, owner).Scan(&ref)
	if err != nil {
		tx.Rollback()
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	// Never hold the account lock during approval/transport. Its original scope
	// must survive the response and is revalidated by ObserveCounter under lock.
	readCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	if err = s.approve(readCtx, scope); err != nil {
		return zero, err
	}
	sample, err := s.read(readCtx, QuotaReadTarget{scope, ref})
	if err != nil {
		return zero, err
	}
	if err = readCtx.Err(); err != nil {
		return zero, err
	}
	if sample.QuotaCounterScope != scope {
		return zero, ErrCounterProof
	}
	clock, err := s.store.a.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	now, err := s.store.a.transactionTime(ctx, clock)
	if err != nil {
		clock.Rollback()
		return zero, err
	}
	if err = clock.Commit(); err != nil {
		return zero, err
	}
	if sample.ObservedAt.IsZero() || sample.ObservedAt.After(now) || now.Sub(sample.ObservedAt) > s.maxAge {
		return zero, ErrCounterStale
	}
	// A GET/LIMITED/readback is NEVER terminal closure or a reset instruction.
	result, err := s.store.ObserveCounter(ctx, sample, false)
	if err != nil {
		return result, err
	}
	if sample.Sample.Limited && !result.Closed {
		if err = s.store.RequestObservedCounterClose(ctx, scope); err != nil && !errors.Is(err, ErrCounterStale) {
			return result, err
		}
	}
	return result, nil
}
