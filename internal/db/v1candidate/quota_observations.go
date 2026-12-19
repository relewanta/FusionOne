package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/traffic"
)

var ErrCounterProof = errors.New("verified_counter_terminal_authority_required")
var ErrCounterStale = errors.New("stale_quota_identity_generation_or_observation")

type QuotaCounterScope struct {
	OwnerID, IdentityID, RestoreEpoch string
	IdentityEpoch, Generation         int64
}
type QuotaObservation struct {
	QuotaCounterScope
	Sample        traffic.CounterSample
	Reference     string
	ReplacementID string
	ObservedAt    time.Time
	NativeStatus  string `json:"native_status,omitempty"`
}

// Server-bound LOCAL verifier, never a client boolean or API200/GET assumption.
// It authenticates exact native identity/epoch/quota and coherent NO_RESET
// counters. The strict contract requires terminal/quiescent final usage for
// action=closed. StockQuotaSource is an explicit owner-waived observation policy,
// not terminal/counter-finality proof; no authority is enabled by default.
type QuotaCounterAuthority interface {
	VerifyCounter(QuotaCounterScope, QuotaObservation, string) error
}

// Startup binding only, before workers; nil deliberately closes observations.
func (s *QuotaStore) SetCounterAuthority(a QuotaCounterAuthority) { s.counter = a }

func quotaScope(ctx context.Context, tx *sql.Tx, owner string, c traffic.CounterState) (QuotaCounterScope, time.Time, error) {
	scope := QuotaCounterScope{OwnerID: owner, IdentityEpoch: c.IdentityEpoch, Generation: c.Generation}
	var hold bool
	var epoch int64
	var state, mode string
	var at sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT r.id,r.epoch,r.state,r.mode,a.last_observed_at FROM bypass_accounts a JOIN remote_identities r ON r.id=a.remote_identity AND r.user_id=a.user_id WHERE a.user_id=$1`, owner).Scan(&scope.IdentityID, &epoch, &state, &mode, &at)
	if err != nil {
		return scope, time.Time{}, err
	}
	if epoch != c.IdentityEpoch || state != "current" || mode != "bypass" {
		return scope, time.Time{}, ErrCounterStale
	}
	err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&scope.RestoreEpoch, &hold)
	if err != nil || hold {
		return scope, time.Time{}, ErrCounterProof
	}
	return scope, at.Time, nil
}

func allocateUsageFIFO(ctx context.Context, tx *sql.Tx, owner string, delta int64) error {
	if delta < 0 {
		return ErrQuotaLedger
	}
	if delta == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,credited_bytes-allocated_used_bytes-refunded_unused_bytes FROM bypass_grants WHERE user_id=$1 AND credited_bytes>allocated_used_bytes+refunded_unused_bytes ORDER BY credit_sequence FOR UPDATE`, owner)
	if err != nil {
		return err
	}
	type grant struct {
		id        string
		available int64
	}
	var grants []grant
	for rows.Next() {
		var g grant
		if err = rows.Scan(&g.id, &g.available); err != nil {
			rows.Close()
			return err
		}
		grants = append(grants, g)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, g := range grants {
		n := g.available
		if n > delta {
			n = delta
		}
		if n > 0 {
			if _, err = tx.ExecContext(ctx, `UPDATE bypass_grants SET allocated_used_bytes=allocated_used_bytes+$2 WHERE id=$1`, g.id, n); err != nil {
				return err
			}
			delta -= n
		}
		if delta == 0 {
			return nil
		}
	}
	return ErrQuotaLedger
}

// ObserveCounter commits one immutable authenticated sample and monotonic
// accounting/FIFO projections together. Old identity/generation/timestamp cannot
// debit a new package. Unknown/reset does not become free bytes or a new epoch.
func (s *QuotaStore) ObserveCounter(ctx context.Context, v QuotaObservation, closing bool) (traffic.CounterState, error) {
	if s.counter == nil || !safeEvidenceRef.MatchString(v.Reference) || v.ObservedAt.IsZero() {
		return traffic.CounterState{}, ErrCounterProof
	}
	tx, state, _, now, err := s.a.begin(ctx, v.OwnerID)
	if err != nil {
		return traffic.CounterState{}, err
	}
	defer tx.Rollback()
	c, err := readCounter(ctx, tx, v.OwnerID)
	if err != nil {
		return c, err
	}
	scope, last, err := quotaScope(ctx, tx, v.OwnerID, c)
	if err != nil {
		return c, err
	}
	if !closing && (scope != v.QuotaCounterScope || c.Closed) && scope.RestoreEpoch == v.RestoreEpoch {
		return s.observeHistorical(ctx, tx, state, c, v, now)
	}
	if scope != v.QuotaCounterScope || v.Sample.IdentityEpoch != scope.IdentityEpoch || v.Sample.Generation != scope.Generation || v.ObservedAt.After(now) || v.ObservedAt.Nanosecond()%1000 != 0 {
		return c, ErrCounterStale
	}
	if _, stock := s.counter.(*StockQuotaSource); closing && stock && !terminalDisabled(ctx, tx, scope.IdentityID, scope.RestoreEpoch) {
		return c, ErrQuotaBarrier
	}
	kind := "sample"
	if closing {
		kind = "closed"
	}
	if s.counter.VerifyCounter(scope, v, kind) != nil {
		return c, ErrCounterProof
	}
	var previous []byte
	err = tx.QueryRowContext(ctx, `SELECT jsonb_build_array(raw_lifetime,period_counter,native_limit,limited,observed_at,kind) FROM traffic_observations WHERE identity_id=$1 AND identity_epoch=$2 AND quota_generation=$3 AND evidence_ref=$4`, v.IdentityID, v.IdentityEpoch, v.Generation, v.Reference).Scan(&previous)
	if err == nil {
		var matches bool
		err = tx.QueryRowContext(ctx, `SELECT $1::jsonb=jsonb_build_array($2::bigint,$3::bigint,$4::bigint,$5::boolean,$6::timestamptz,$7::text)`, string(previous), v.Sample.RawLifetime, v.Sample.PeriodCounter, v.Sample.NativeLimit, v.Sample.Limited, v.ObservedAt, kind).Scan(&matches)
		if err != nil {
			return c, err
		}
		if !matches {
			return c, ErrCounterStale
		}
		return c, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return c, err
	}
	var disputed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM quota_late_observations WHERE user_id=$1 AND disposition='contradictory')`, v.OwnerID).Scan(&disputed); err != nil {
		return c, err
	}
	if disputed {
		return c, ErrQuotaBarrier
	}
	if v.ObservedAt.Before(last) || c.Closed {
		return c, ErrCounterStale
	}
	var next traffic.CounterState
	if closing {
		next, err = c.CloseGeneration(v.Sample)
	} else {
		next, err = c.Observe(v.Sample)
	}
	if err != nil {
		// A still-unsettled LIMITED floor is expected pending work. Do not erase
		// debt or pretend a final counter barrier was satisfied.
		if closing && v.Sample.RawLifetime >= c.RawHighwater && v.Sample.RawLifetime < c.EffectiveHighwater && v.Sample.PeriodCounter >= c.PeriodHighwater {
			return c, ErrQuotaBarrier
		}
		caseID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:counter-case:"+v.IdentityID+":"+v.Reference))
		raw, _ := json.Marshal(map[string]string{"identity_id": v.IdentityID, "reference": v.Reference, "code": "counter_reset_or_invalid"})
		_, e := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'counter_authority','counter_reset_or_invalid','quota_resolution',$2,$3) ON CONFLICT(id) DO NOTHING`, caseID, string(raw), now)
		if e != nil {
			return c, e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE bypass_accounts SET applied_state='unknown',last_observed_at=GREATEST(last_observed_at,$2) WHERE user_id=$1`, v.OwnerID, v.ObservedAt); e != nil {
			return c, e
		}
		if _, e = s.a.refresh(ctx, tx, v.OwnerID, state, now); e != nil {
			return c, e
		}
		if e = tx.Commit(); e != nil {
			return c, e
		}
		return c, err
	}
	if err = allocateUsageFIFO(ctx, tx, v.OwnerID, next.Billable-c.Billable); err != nil {
		return c, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO traffic_observations(id,user_id,identity_id,restore_epoch,identity_epoch,quota_generation,raw_lifetime,period_counter,native_limit,limited,evidence_ref,observed_at,kind) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, uuid.NewString(), v.OwnerID, v.IdentityID, v.RestoreEpoch, v.IdentityEpoch, v.Generation, v.Sample.RawLifetime, v.Sample.PeriodCounter, v.Sample.NativeLimit, v.Sample.Limited, v.Reference, v.ObservedAt, kind)
	if err != nil {
		return c, err
	}
	before, _ := c.Remaining()
	after, _ := next.Remaining()
	if c.Credited > 0 && before > 0 && after == 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO quota_exhaustion_notifications(user_id,identity_id,restore_epoch,identity_epoch,quota_generation,credited_bytes,original_due_at,next_attempt_at) VALUES($1,$2,$3,$4,$5,$6,$7,$7) ON CONFLICT DO NOTHING`, v.OwnerID, v.IdentityID, v.RestoreEpoch, v.IdentityEpoch, v.Generation, c.Credited, now)
		if err != nil {
			return c, err
		}
	}
	if closing {
		if err = recordQuotaBoundary(ctx, tx, scope, next, "closed", v.ObservedAt); err != nil {
			return c, err
		}
	}
	if err = writeCounter(ctx, tx, v.OwnerID, next); err != nil {
		return c, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE bypass_accounts SET last_observed_at=$2 WHERE user_id=$1`, v.OwnerID, v.ObservedAt)
	if err != nil {
		return c, err
	}
	if _, err = s.a.refresh(ctx, tx, v.OwnerID, state, now); err != nil {
		return c, err
	}
	return next, tx.Commit()
}
