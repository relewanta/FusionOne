package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/traffic"
)

// Startup server configuration, never a client selection or actual capability.
func (s *QuotaStore) SetNativeSquads(ids []uuid.UUID) error {
	if len(ids) == 0 || len(ids) > 100 {
		return ErrCounterProof
	}
	v := append([]uuid.UUID(nil), ids...)
	sort.Slice(v, func(i, j int) bool { return v[i].String() < v[j].String() })
	for i, id := range v {
		if id == uuid.Nil || (i > 0 && id == v[i-1]) {
			return ErrCounterProof
		}
	}
	s.squads = v
	return nil
}

func (s *QuotaStore) nativePlan(ctx context.Context, tx *sql.Tx, owner, identity string, v EntitlementTerms) (VPNNativeTarget, int64, error) {
	if s.counter == nil || len(s.squads) == 0 {
		return VPNNativeTarget{}, 0, nil
	}
	var bound, status string
	var epoch, generation int64
	err := tx.QueryRowContext(ctx, `SELECT a.remote_identity,a.applied_state,r.epoch,a.quota_generation FROM bypass_accounts a JOIN remote_identities r ON r.id=a.remote_identity AND r.user_id=a.user_id WHERE a.user_id=$1`, owner).Scan(&bound, &status, &epoch, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return VPNNativeTarget{}, 0, nil
	}
	if err != nil {
		return VPNNativeTarget{}, 0, err
	}
	c, err := readCounter(ctx, tx, owner)
	if errors.Is(err, ErrQuotaLedger) || errors.Is(err, traffic.ErrInvalidCounter) {
		if _, e := tx.ExecContext(ctx, `UPDATE bypass_accounts SET applied_state='unknown' WHERE user_id=$1`, owner); e != nil {
			return VPNNativeTarget{}, 0, e
		}
		caseID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:quota-ledger-case:"+owner))
		if _, e := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'quota_planner','quota_ledger_mismatch','quota_resolution','{"code":"quota_ledger_mismatch"}') ON CONFLICT(id) DO NOTHING`, caseID); e != nil {
			return VPNNativeTarget{}, 0, e
		}
		return VPNNativeTarget{}, generation, nil
	}
	if err != nil {
		return VPNNativeTarget{}, 0, err
	}
	if bound != identity || epoch != c.IdentityEpoch || c.Closed || status == "unknown" || v.AccountState != "enabled" || v.Current == nil || v.Current.AppliedAnchorVersion != v.Current.AnchorVersion || v.Devices <= 0 || v.Expiry == nil {
		return VPNNativeTarget{}, c.Generation, nil
	}
	if held, err := refundQuotaHeld(ctx, tx, owner); err != nil {
		return VPNNativeTarget{}, 0, err
	} else if held {
		return VPNNativeTarget{}, c.Generation, nil
	}
	var closing bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE action='quota_close_requested' AND safe_diff->>'identity_id'=$1 AND (safe_diff->>'generation')::bigint=$2)`, identity, c.Generation).Scan(&closing); err != nil {
		return VPNNativeTarget{}, 0, err
	}
	if closing {
		return VPNNativeTarget{}, c.Generation, nil
	}
	var safe bool
	err = tx.QueryRowContext(ctx, `SELECT bypass_hash=$1 FROM inbound_guard_state WHERE singleton`, decreaseHash(s.squads)).Scan(&safe)
	if errors.Is(err, sql.ErrNoRows) {
		return VPNNativeTarget{}, c.Generation, nil
	}
	if err != nil {
		return VPNNativeTarget{}, 0, err
	}
	if !safe {
		return VPNNativeTarget{}, c.Generation, nil
	}
	limit, enabled, err := c.NativeAbsoluteLimit(c.PeriodHighwater, true)
	if err != nil {
		return VPNNativeTarget{}, 0, err
	}
	if !enabled {
		return VPNNativeTarget{}, c.Generation, nil
	}
	cap := v.Devices
	expiry := *v.Expiry
	squads := make([]string, len(s.squads))
	for i, id := range s.squads {
		squads[i] = id.String()
	}
	return VPNNativeTarget{Enabled: true, Devices: &cap, Expiry: &expiry, Squads: squads, TrafficLimitBytes: &limit, TrafficStrategy: "NO_RESET"}, c.Generation, nil
}

func terminalDisabled(ctx context.Context, tx *sql.Tx, id, epoch string) bool {
	var ready bool
	err := tx.QueryRowContext(ctx, `SELECT p.phase='terminal' AND p.desired_generation=p.applied_generation AND a.phase='terminal' AND a.restore_epoch::text=$2::text AND p.desired->>'restore_epoch'=$2::text AND p.desired->'native'->>'enabled'='false' AND p.applied_proof->>'readback_known'='true' FROM vpn_projection p JOIN vpn_write_attempts a ON a.id=p.last_attempt_id WHERE p.identity_id=$1`, id, epoch).Scan(&ready)
	return err == nil && ready
}

// Persistent close intent uses the existing source audit, not a second queue.
// It disables this generation through T035 before terminal counter settlement.
func (s *QuotaStore) RequestCounterClose(ctx context.Context, owner string) error {
	return s.requestCounterClose(ctx, owner, nil)
}

// A late LIMITED observation cannot close a newer topped-up generation.
func (s *QuotaStore) RequestObservedCounterClose(ctx context.Context, scope QuotaCounterScope) error {
	return s.requestCounterClose(ctx, scope.OwnerID, &scope)
}
func (s *QuotaStore) requestCounterClose(ctx context.Context, owner string, expected *QuotaCounterScope) error {
	tx, state, _, now, err := s.a.begin(ctx, owner)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	c, err := readCounter(ctx, tx, owner)
	if err != nil {
		return err
	}
	if expected != nil {
		current, _, e := quotaScope(ctx, tx, owner, c)
		if e != nil {
			return e
		}
		if current != *expected {
			return ErrCounterStale
		}
	}

	if c.Closed {
		return tx.Commit()
	}
	if err = s.a.quotaCloseTx(ctx, tx, owner, c.Generation, now); err != nil {
		return err
	}
	if _, err = s.a.refresh(ctx, tx, owner, state, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (a *PeriodAllocator) quotaCloseTx(ctx context.Context, tx *sql.Tx, owner string, generation int64, now time.Time) error {
	var identity string
	if err := tx.QueryRowContext(ctx, `SELECT remote_identity FROM bypass_accounts WHERE user_id=$1`, owner).Scan(&identity); err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]any{"identity_id": identity, "generation": generation})
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:quota-close:"+identity+":"+string(raw)))
	_, err := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'quota_worker','counter_barrier_required','quota_close_requested',$2,$3) ON CONFLICT(id) DO NOTHING`, id, string(raw), now)
	return err
}

// OpenGeneration is a durable plan, NOT a remote write. Real authority must
// prove closed identity +settled coherent counters/NO_RESET; nil stays closed.
func (s *QuotaStore) OpenGeneration(ctx context.Context, v QuotaObservation) (traffic.CounterState, error) {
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
	if scope != v.QuotaCounterScope || v.Sample.IdentityEpoch != c.IdentityEpoch || v.Sample.Generation != c.Generation || v.ObservedAt.Before(last) || v.ObservedAt.After(now) || v.Sample.RawLifetime != c.RawHighwater || v.Sample.PeriodCounter != c.PeriodHighwater {
		return c, ErrCounterStale
	}
	var currentStatus string
	if err = tx.QueryRowContext(ctx, `SELECT applied_state FROM bypass_accounts WHERE user_id=$1`, v.OwnerID).Scan(&currentStatus); err != nil {
		return c, err
	}
	if currentStatus == "unknown" {
		return c, ErrQuotaBarrier
	}
	if held, err := refundQuotaHeld(ctx, tx, v.OwnerID); err != nil {
		return c, err
	} else if held {
		return c, ErrQuotaBarrier
	}
	if !c.Closed || !terminalDisabled(ctx, tx, v.IdentityID, scope.RestoreEpoch) || s.counter.VerifyCounter(scope, v, "open") != nil {
		return c, ErrCounterProof
	}
	terms, err := s.a.refresh(ctx, tx, v.OwnerID, state, now)
	if err != nil {
		return c, err
	}
	if state != "enabled" || terms.Current == nil || terms.Current.AppliedAnchorVersion != terms.Current.AnchorVersion {
		return c, ErrQuotaBarrier
	}
	if err = requireSafePolicy(ctx, tx, terms.Current.Policy.Hash(), now); err != nil {
		return c, err
	}
	if len(s.squads) == 0 {
		return c, ErrCounterProof
	}
	queue, ok := s.a.activation.(*VPNQueue)
	if !ok {
		return c, ErrCounterProof
	}
	if _, err = queue.activationBoundary(ctx, v.OwnerID, false); err != nil {
		return c, ErrQuotaBarrier
	}
	next, err := c.OpenGeneration()
	if err != nil {
		return c, err
	}
	if err = recordQuotaBoundary(ctx, tx, v.QuotaCounterScope, next, "open", now); err != nil {
		return c, err
	}
	if err = writeCounter(ctx, tx, v.OwnerID, next); err != nil {
		return c, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE bypass_accounts SET applied_state='pending',last_observed_at=$2 WHERE user_id=$1`, v.OwnerID, v.ObservedAt)
	if err != nil {
		return c, err
	}
	raw, _ := json.Marshal(map[string]any{"identity_id": v.IdentityID, "generation": next.Generation, "reference": v.Reference})
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'counter_authority','verified_closed_counter_barrier','quota_open',$2,$3)`, uuid.NewString(), string(raw), now)
	if err != nil {
		return c, err
	}
	if _, err = s.a.refresh(ctx, tx, v.OwnerID, state, now); err != nil {
		return c, err
	}
	return next, tx.Commit()
}

// Reissue requires both server-managed tombstone/current bindings and closed
// native proofs. It moves accounting offset, never purchased/used byte sources.
func (s *QuotaStore) ReissueCounter(ctx context.Context, v QuotaObservation) (traffic.CounterState, error) {
	return s.reissueCounter(ctx, v, nil)
}
func (s *QuotaStore) reissueCounter(ctx context.Context, v QuotaObservation, guard func(context.Context, *sql.Tx, string, time.Time) error) (traffic.CounterState, error) {
	if s.counter == nil || !validCatalogID(v.ReplacementID) || !safeEvidenceRef.MatchString(v.Reference) {
		return traffic.CounterState{}, ErrCounterProof
	}
	tx, state, _, now, err := s.a.begin(ctx, v.OwnerID)
	if err != nil {
		return traffic.CounterState{}, err
	}
	defer tx.Rollback()
	if guard != nil {
		if err = guard(ctx, tx, v.OwnerID, now); err != nil {
			return traffic.CounterState{}, err
		}
	}
	c, err := readCounter(ctx, tx, v.OwnerID)
	if err != nil {
		return c, err
	}
	if !c.Closed {
		return c, ErrQuotaBarrier
	}
	var oldID, oldState, mode, epoch string
	var oldEpoch, newEpoch int64
	var hold bool
	var last sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT r.id,r.state,r.mode,r.epoch,a.last_observed_at FROM bypass_accounts a JOIN remote_identities r ON r.id=a.remote_identity AND r.user_id=a.user_id WHERE a.user_id=$1`, v.OwnerID).Scan(&oldID, &oldState, &mode, &oldEpoch, &last)
	if err != nil {
		return c, err
	}
	err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&epoch, &hold)
	if err != nil || hold {
		return c, ErrCounterProof
	}
	scope := QuotaCounterScope{v.OwnerID, oldID, epoch, oldEpoch, c.Generation}
	if scope != v.QuotaCounterScope || oldState != "retired" || mode != "bypass" || oldEpoch != c.IdentityEpoch || v.ObservedAt.IsZero() || v.ObservedAt.After(now) || v.ObservedAt.Before(last.Time) || v.Sample.IdentityEpoch != c.IdentityEpoch || v.Sample.Generation != c.Generation || v.Sample.RawLifetime != c.RawHighwater || v.Sample.PeriodCounter != c.PeriodHighwater {
		return c, ErrCounterStale
	}
	err = tx.QueryRowContext(ctx, `SELECT epoch FROM remote_identities WHERE id=$1 AND user_id=$2 AND mode='bypass' AND state='current'`, v.ReplacementID, v.OwnerID).Scan(&newEpoch)
	if err != nil {
		return c, err
	}
	if newEpoch != oldEpoch+1 || !terminalDisabled(ctx, tx, oldID, epoch) || !terminalDisabled(ctx, tx, v.ReplacementID, epoch) || s.counter.VerifyCounter(scope, v, "reissue") != nil {
		return c, ErrCounterProof
	}
	next, err := c.Reissue()
	if err != nil {
		return c, err
	}
	if err = writeCounter(ctx, tx, v.OwnerID, next); err != nil {
		return c, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE bypass_accounts SET remote_identity=$2,applied_state='paused',last_observed_at=$3 WHERE user_id=$1`, v.OwnerID, v.ReplacementID, v.ObservedAt)
	if err != nil {
		return c, err
	}
	raw, _ := json.Marshal(map[string]any{"old_identity": oldID, "new_identity": v.ReplacementID, "offset": next.Offset, "reference": v.Reference})
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'counter_authority','verified_identity_reissue','quota_reissue',$2,$3)`, uuid.NewString(), string(raw), now)
	if err != nil {
		return c, err
	}
	if _, err = s.a.refresh(ctx, tx, v.OwnerID, state, now); err != nil {
		return c, err
	}
	return next, tx.Commit()
}
