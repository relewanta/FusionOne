package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/domain/traffic"
)

var ErrQuotaBarrier = errors.New("quota_generation_counter_barrier_required")
var ErrQuotaLedger = errors.New("quota_source_ledger_mismatch")

// QuotaStore consumes verified durable paid sources, not webhook/client values.
// This slice issues ledger credit only; no remote quota or traffic is invented.
type QuotaStore struct {
	a       *PeriodAllocator
	counter QuotaCounterAuthority
	squads  []uuid.UUID
	changes QuotaChangeAuthority
}

func NewQuotaStore(ctx context.Context, a *PeriodAllocator) (*QuotaStore, error) {
	if a == nil {
		return nil, ErrQuotaLedger
	}
	if err := Verify(ctx, a.db, Fingerprint()); err != nil {
		return nil, err
	}
	if a.quota != nil {
		return nil, ErrQuotaLedger
	}
	s := &QuotaStore{a: a}
	a.quota = s
	return s, nil
}

type QuotaGrant struct {
	ID, OrderID, OwnerID string
	Bytes, Sequence      int64
	GrantedAt            time.Time
}

func readCounter(ctx context.Context, tx *sql.Tx, owner string) (traffic.CounterState, error) {
	var s traffic.CounterState
	err := tx.QueryRowContext(ctx, `SELECT credited_bytes,billable_used_bytes,overrun_bytes,raw_highwater,effective_highwater,counter_offset,period_highwater,limited_floor,limited_seen,counter_epoch,quota_generation,billable_ceiling,generation_closed FROM bypass_accounts WHERE user_id=$1 FOR UPDATE`, owner).Scan(&s.Credited, &s.Billable, &s.Overrun, &s.RawHighwater, &s.EffectiveHighwater, &s.Offset, &s.PeriodHighwater, &s.LimitedFloor, &s.LimitedSeen, &s.IdentityEpoch, &s.Generation, &s.Ceiling, &s.Closed)
	if err != nil {
		return s, err
	}
	if _, err = s.Remaining(); err != nil {
		return s, err
	}
	var credited, used int64
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(credited_bytes::numeric-refunded_unused_bytes),0),COALESCE(SUM(allocated_used_bytes::numeric),0) FROM bypass_grants WHERE user_id=$1`, owner).Scan(&credited, &used)
	if err != nil {
		return s, err
	}
	if credited != s.Credited || used != s.Billable {
		return s, ErrQuotaLedger
	}
	return s, nil
}
func writeCounter(ctx context.Context, tx *sql.Tx, owner string, s traffic.CounterState) error {
	if _, err := s.Remaining(); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE bypass_accounts SET credited_bytes=$2,billable_used_bytes=$3,overrun_bytes=$4,raw_highwater=$5,effective_highwater=$6,counter_offset=$7,period_highwater=$8,limited_floor=$9,limited_seen=$10,counter_epoch=$11,quota_generation=$12,billable_ceiling=$13,generation_closed=$14,revision=revision+1 WHERE user_id=$1`, owner, s.Credited, s.Billable, s.Overrun, s.RawHighwater, s.EffectiveHighwater, s.Offset, s.PeriodHighwater, s.LimitedFloor, s.LimitedSeen, s.IdentityEpoch, s.Generation, s.Ceiling, s.Closed)
	return err
}
func quotaGrant(row catalogScanner) (QuotaGrant, error) {
	var g QuotaGrant
	err := row.Scan(&g.ID, &g.OrderID, &g.OwnerID, &g.Bytes, &g.Sequence, &g.GrantedAt)
	return g, err
}

const quotaGrantSelect = `SELECT id,source_order,user_id,credited_bytes,credit_sequence,granted_at FROM bypass_grants WHERE source_order=$1 AND user_id=$2`

func (s *QuotaStore) GrantPaid(ctx context.Context, order, owner string) (QuotaGrant, error) {
	return s.grantPaid(ctx, order, owner, nil)
}

func (s *QuotaStore) grantPaid(ctx context.Context, order, owner string, guard func(*sql.Tx, time.Time) error) (QuotaGrant, error) {
	if !validCatalogID(order) {
		return QuotaGrant{}, orderdraft.ErrInvalid
	}
	tx, state, revision, now, err := s.a.begin(ctx, owner)
	if err != nil {
		return QuotaGrant{}, err
	}
	defer tx.Rollback()
	if guard != nil {
		if err = guard(tx, now); err != nil {
			return QuotaGrant{}, err
		}
	}
	d, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2 FOR UPDATE`, order, owner))
	if err != nil {
		return QuotaGrant{}, err
	}
	v := d.Quote.Snapshot()
	if v.Kind != "bypass_pack" || v.Bypass == nil {
		return QuotaGrant{}, orderdraft.ErrInvalid
	}
	old, err := quotaGrant(tx.QueryRowContext(ctx, quotaGrantSelect, order, owner))
	if err == nil {
		if old.Bytes != v.Bypass.Bytes {
			return QuotaGrant{}, ErrQuotaLedger
		}
		return old, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return QuotaGrant{}, err
	}
	// Recovery admission is fail-closed when a hold has been established. Existing
	// source replay above remains historical and cannot re-credit a restored lot.
	var recoveryHold bool
	err = tx.QueryRowContext(ctx, `SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&recoveryHold)
	if err != nil && err != sql.ErrNoRows {
		return QuotaGrant{}, err
	}
	if recoveryHold {
		return QuotaGrant{}, ErrQuotaBarrier
	}
	var event, job, kind, currency string
	var amount int64
	err = tx.QueryRowContext(ctx, `SELECT f.id,j.state,f.kind,f.amount_minor,f.currency FROM fulfillment_jobs j JOIN financial_events f ON f.id=j.paid_event_id AND f.order_id=j.order_id AND f.user_id=j.user_id WHERE j.order_id=$1 AND j.user_id=$2 FOR UPDATE OF j`, order, owner).Scan(&event, &job, &kind, &amount, &currency)
	if err != nil {
		return QuotaGrant{}, err
	}
	if kind != "paid" || amount != v.AmountMinor || currency != "RUB" || d.Status != "paid" || job != "pending" || state != "enabled" || revision != d.AccountRevision {
		caseID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:quota-resolution:"+order))
		_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'verified_paid_source','source_not_applicable','quota_resolution',jsonb_build_object('order_id',$2::text,'event_id',$3::text),$4) ON CONFLICT(id) DO NOTHING`, caseID, order, event, now)
		if err != nil {
			return QuotaGrant{}, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE fulfillment_jobs SET state='resolution_required',lease_token=NULL,lease_until=NULL,updated_at=$2 WHERE order_id=$1`, order, now)
		if err != nil {
			return QuotaGrant{}, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE orders SET status='resolution_required',allowed_actions=ARRAY['view','resolve','refund_request'] WHERE id=$1 AND status<>'refunded'`, order)
		if err != nil {
			return QuotaGrant{}, err
		}
		if err = tx.Commit(); err != nil {
			return QuotaGrant{}, err
		}
		return QuotaGrant{}, ErrAllocationResolution
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO bypass_accounts(user_id,credited_bytes,billable_used_bytes,raw_highwater,counter_offset,counter_epoch,quota_generation,applied_state) VALUES($1,0,0,0,0,1,0,'paused') ON CONFLICT(user_id) DO NOTHING`, owner)
	if err != nil {
		return QuotaGrant{}, err
	}
	counter, err := readCounter(ctx, tx, owner)
	if err != nil {
		return QuotaGrant{}, err
	}
	if !counter.Closed {
		return QuotaGrant{}, ErrQuotaBarrier
	}
	counter, err = counter.Credit(v.Bypass.Bytes)
	if err != nil {
		return QuotaGrant{}, err
	}
	grantID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:paid-bypass:"+order))
	_, err = tx.ExecContext(ctx, `INSERT INTO bypass_grants(id,user_id,source_kind,source_ref,source_order,credited_bytes,allocated_used_bytes,refunded_unused_bytes,actor,reason,granted_at) VALUES($1,$2,'paid',$3,$4,$5,0,0,'verified_paid_source','bypass_purchase',$6)`, grantID, owner, event, order, v.Bypass.Bytes, now)
	if err != nil {
		return QuotaGrant{}, err
	}
	if err = writeCounter(ctx, tx, owner, counter); err != nil {
		return QuotaGrant{}, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE fulfillment_jobs SET state='allocated',lease_token=NULL,lease_until=NULL,updated_at=$2 WHERE order_id=$1`, order, now)
	if err != nil {
		return QuotaGrant{}, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE orders SET status='access_pending',allowed_actions=ARRAY['view'] WHERE id=$1`, order)
	if err != nil {
		return QuotaGrant{}, err
	}
	if _, err = s.a.refresh(ctx, tx, owner, state, now); err != nil {
		return QuotaGrant{}, err
	}
	g, err := quotaGrant(tx.QueryRowContext(ctx, quotaGrantSelect, order, owner))
	if err != nil {
		return QuotaGrant{}, err
	}
	return g, tx.Commit()
}
