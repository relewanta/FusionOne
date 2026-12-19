package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"remnawave-fusion/internal/domain/traffic"
)

func recordQuotaBoundary(ctx context.Context, tx *sql.Tx, scope QuotaCounterScope, c traffic.CounterState, kind string, now time.Time) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO quota_generation_history(user_id,identity_id,restore_epoch,identity_epoch,quota_generation,kind,snapshot,recorded_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, scope.OwnerID, scope.IdentityID, scope.RestoreEpoch, c.IdentityEpoch, c.Generation, kind, string(raw), now)
	return err
}

// historical authority must authenticate the ORIGINAL measurement scope, not
// relabel a current GET with an old generation. A sealed final boundary covers
// delayed delivery, never permits guessing how mixed-generation bytes split.
// Contradictions survive restarts and stop further ambiguous charging.
func (s *QuotaStore) observeHistorical(ctx context.Context, tx *sql.Tx, state string, current traffic.CounterState, v QuotaObservation, now time.Time) (traffic.CounterState, error) {
	if v.Sample.IdentityEpoch != v.IdentityEpoch || v.Sample.Generation != v.Generation || v.IdentityEpoch <= 0 || v.Generation <= 0 || v.Sample.RawLifetime < 0 || v.Sample.PeriodCounter < 0 || v.Sample.NativeLimit <= 0 || v.ObservedAt.After(now) || v.ObservedAt.Nanosecond()%1000 != 0 {
		return current, ErrCounterStale
	}
	if s.counter.VerifyCounter(v.QuotaCounterScope, v, "historical") != nil {
		return current, ErrCounterStale
	}
	var raw []byte
	var closedAt time.Time
	err := tx.QueryRowContext(ctx, `SELECT snapshot,recorded_at FROM quota_generation_history WHERE user_id=$1 AND identity_id=$2 AND restore_epoch=$3 AND identity_epoch=$4 AND quota_generation=$5 AND kind='closed'`, v.OwnerID, v.IdentityID, v.RestoreEpoch, v.IdentityEpoch, v.Generation).Scan(&raw, &closedAt)
	if err == sql.ErrNoRows {
		return current, ErrCounterStale
	}
	if err != nil {
		return current, err
	}
	var final traffic.CounterState
	if err = json.Unmarshal(raw, &final); err != nil {
		return current, err
	}
	disposition := "covered"
	if v.Sample.RawLifetime > final.RawHighwater || v.Sample.PeriodCounter > final.PeriodHighwater || v.ObservedAt.After(closedAt) {
		disposition = "contradictory"
	}
	sample, _ := json.Marshal(v.Sample)
	var matches bool
	err = tx.QueryRowContext(ctx, `SELECT sample=$6::jsonb AND observed_at=$7 FROM quota_late_observations WHERE user_id=$1 AND identity_id=$2 AND identity_epoch=$3 AND quota_generation=$4 AND evidence_ref=$5`, v.OwnerID, v.IdentityID, v.IdentityEpoch, v.Generation, v.Reference, string(sample), v.ObservedAt).Scan(&matches)
	if err == nil {
		if !matches {
			return current, ErrCounterStale
		}
	} else if err == sql.ErrNoRows {
		_, err = tx.ExecContext(ctx, `INSERT INTO quota_late_observations(user_id,identity_id,restore_epoch,identity_epoch,quota_generation,evidence_ref,sample,observed_at,received_at,disposition) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, v.OwnerID, v.IdentityID, v.RestoreEpoch, v.IdentityEpoch, v.Generation, v.Reference, string(sample), v.ObservedAt, now, disposition)
		if err != nil {
			return current, err
		}
	} else {
		return current, err
	}
	if disposition == "contradictory" {
		if _, err = tx.ExecContext(ctx, `UPDATE bypass_accounts SET applied_state='unknown' WHERE user_id=$1`, v.OwnerID); err != nil {
			return current, err
		}
		if _, err = s.a.refresh(ctx, tx, v.OwnerID, state, now); err != nil {
			return current, err
		}
	}
	if err = tx.Commit(); err != nil {
		return current, err
	}
	if disposition == "contradictory" {
		return current, ErrQuotaBarrier
	}
	return current, nil
}
