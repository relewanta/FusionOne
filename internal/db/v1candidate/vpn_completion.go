package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"time"

	"github.com/google/uuid"
)

func sameNative(a, b VPNNativeTarget) bool {
	if a.Enabled != b.Enabled {
		return false
	}
	if !a.Enabled {
		return true
	}
	if a.Devices == nil || b.Devices == nil || *a.Devices != *b.Devices || a.Expiry == nil || b.Expiry == nil || !a.Expiry.Equal(*b.Expiry) {
		return false
	}
	// A stale finite quota/reset policy on ordinary access is not the desired
	// unlimited state. Compare absence as well as presence; late partial writes
	// must not become an applied acknowledgement merely by matching cap/expiry.
	if a.TrafficLimitBytes == nil {
		if b.TrafficLimitBytes != nil || a.TrafficStrategy != "" || b.TrafficStrategy != "" {
			return false
		}
	} else if *a.TrafficLimitBytes <= 0 || b.TrafficLimitBytes == nil || *a.TrafficLimitBytes != *b.TrafficLimitBytes || a.TrafficStrategy != "NO_RESET" || b.TrafficStrategy != a.TrafficStrategy {
		return false
	}
	x, y := append([]string(nil), a.Squads...), append([]string(nil), b.Squads...)
	sort.Strings(x)
	sort.Strings(y)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

func sameDeviceRegistry(d VPNDesired, c VPNCompletion) bool {
	return !d.Native.Enabled || (!d.AdmissionBlocked && d.RegistryHash != "" && c.RegistryRevision == d.RegistryRevision && c.RegistryHash == d.RegistryHash)
}

// Complete records an authenticated receipt. In strict mode it is terminal;
// owner-waived stock mode records only the explicit observation basis. Closing
// that local attempt makes no claim of remote quiescence. Only a CURRENT
// unexpired lease + current scope + latest whole target advances applied state.
func (q *VPNQueue) Complete(ctx context.Context, s VPNWriteScope, c VPNCompletion) (bool, error) {
	if q.driver == nil {
		return false, ErrVPNTerminal
	}
	tx, state, _, now, err := q.periods.begin(ctx, s.OwnerID)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	terms, err := q.periods.refresh(ctx, tx, s.OwnerID, state, now)
	if err != nil {
		return false, err
	}
	var raw []byte
	var storedPhase string
	var started time.Time
	err = tx.QueryRowContext(ctx, `SELECT desired,started_at,phase FROM vpn_write_attempts WHERE id=$1 AND identity_id=$2 AND restore_epoch=$3 AND identity_epoch=$4 AND generation=$5 FOR UPDATE`, s.AttemptID, s.IdentityID, s.RestoreEpoch, s.IdentityEpoch, s.Generation).Scan(&raw, &started, &storedPhase)
	if err != nil {
		return false, err
	}
	expected, err := decodeVPN(raw)
	if err != nil || decreaseHash(expected) != s.snapshotHash || expected.OwnerID != s.OwnerID {
		return false, ErrVPNStale
	}
	canonical := s
	canonical.Desired = expected
	canonical.StartedAt = started
	completed, valid := c.completedAt()
	if !valid || (c.Kind == StockObservationKind && !q.policy.AcceptStockObservations) || !safeEvidenceRef.MatchString(c.Reference) || !safeEvidenceRef.MatchString(c.Kind) || completed.Before(started) || completed.After(now) || (c.ReadbackKnown && (c.ObservedAt.Before(completed) || c.ObservedAt.After(now))) || q.driver.VerifyCompletion(canonical, c) != nil {
		return false, ErrVPNTerminal
	}
	// Store only required native fields/reference, never an entire SDK response,
	// credential, user email, subscription URL or arbitrary transport error.
	c.TerminalAt = c.TerminalAt.UTC()
	c.ObservedAt = c.ObservedAt.UTC()
	if !c.ReadbackKnown {
		c.Observed, c.ObservedAt = VPNNativeTarget{}, time.Time{}
	} else if sameNative(expected.Native, c.Observed) && sameDeviceRegistry(expected, c) {
		c.Observed = expected.Native
	}
	proof, _ := json.Marshal(c)
	if len(proof) > 64*1024 {
		return false, ErrVPNTerminal
	}
	if storedPhase != "terminal" {
		// Legacy column/phase names mean this LOCAL attempt is closed. The JSON
		// receipt distinguishes real terminal evidence from accepted stock risk;
		// stock receipts leave terminal_at in JSON zero and attest only observation.
		if _, err = tx.ExecContext(ctx, `UPDATE vpn_write_attempts SET phase='terminal',terminal_at=$2,terminal_proof=$3 WHERE id=$1`, s.AttemptID, completed, string(proof)); err != nil {
			return false, err
		}
	}
	var desired []byte
	var generation, identityEpoch int64
	var lease, last sql.NullString
	var until sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT p.desired_generation,p.desired,p.lease_token,p.lease_until,p.last_attempt_id,r.epoch FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE p.identity_id=$1 AND r.user_id=$2 FOR UPDATE OF p`, s.IdentityID, s.OwnerID).Scan(&generation, &desired, &lease, &until, &last, &identityEpoch)
	if err != nil {
		return false, err
	}
	latest, err := decodeVPN(desired)
	if err != nil {
		return false, err
	}
	var epoch string
	hold := true
	err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&epoch, &hold)
	if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	currentLease := lease.Valid && lease.String == s.LeaseToken
	applied := c.ReadbackKnown && sameNative(latest.Native, c.Observed) && sameDeviceRegistry(latest, c) && last.Valid && last.String == s.AttemptID && currentLease && until.Valid && until.Time.After(now) && !hold && epoch == s.RestoreEpoch && identityEpoch == s.IdentityEpoch && generation == s.Generation && decreaseHash(latest) == s.snapshotHash
	if applied {
		var sourceAck any
		if latest.PeriodID != "" && latest.CommonDevices > 0 && !latest.RecoveryHold && !latest.PolicyBlocked && !latest.AdmissionBlocked {
			sourceAck = "source_activation_pending"
		}
		_, err = tx.ExecContext(ctx, `UPDATE vpn_projection SET phase='terminal',applied_generation=$2,applied_at=$3,applied_proof=$4,lease_token=NULL,lease_until=NULL,last_safe_error=$5,next_attempt_at=$3 WHERE identity_id=$1`, s.IdentityID, s.Generation, now, string(proof), sourceAck)
		if err != nil {
			return false, err
		}
		if latest.Mode == "ordinary" && latest.Native.Enabled {
			for _, renewal := range terms.coveredRenewals {
				if err = confirmAppliedRenewal(ctx, tx, renewal, now); err != nil {
					return false, err
				}
			}
		}
		if latest.Mode == "bypass" {
			status := "paused"
			if latest.Native.Enabled {
				status = "applied"
			}
			if _, err = tx.ExecContext(ctx, `UPDATE bypass_accounts SET applied_state=CASE WHEN applied_state='unknown' AND $3='paused' THEN applied_state ELSE $3 END WHERE user_id=$1 AND remote_identity=$2 AND quota_generation=$4`, s.OwnerID, s.IdentityID, status, latest.QuotaGeneration); err != nil {
				return false, err
			}
			if latest.Native.Enabled {
				if _, err = tx.ExecContext(ctx, `UPDATE fulfillment_jobs j SET state='applied',lease_token=NULL,lease_until=NULL,updated_at=$2 FROM bypass_grants g WHERE g.user_id=$1 AND g.source_order=j.order_id AND j.state='allocated'`, s.OwnerID, now); err != nil {
					return false, err
				}
				if _, err = tx.ExecContext(ctx, `UPDATE orders o SET status='fulfilled',allowed_actions=ARRAY['view'] FROM bypass_grants g JOIN fulfillment_jobs j ON j.order_id=g.source_order WHERE g.user_id=$1 AND o.id=g.source_order AND j.state='applied' AND o.status='access_pending'`, s.OwnerID); err != nil {
					return false, err
				}
			}
		}
	} else if last.Valid && last.String == s.AttemptID {
		// A stale callback must not release another resolver's lease or mark newer
		// desired state applied; its terminal fact merely clears the native hazard.
		next := now
		var safeError any
		if generation == s.Generation && decreaseHash(latest) == s.snapshotHash && (!c.ReadbackKnown || !sameNative(latest.Native, c.Observed) || !sameDeviceRegistry(latest, c)) {
			next, safeError = now.Add(q.policy.RetryDelay), "native_target_not_observed"
		}
		_, err = tx.ExecContext(ctx, `UPDATE vpn_projection SET phase='terminal',next_attempt_at=$2,last_safe_error=$4,lease_token=CASE WHEN lease_token=$3 THEN NULL ELSE lease_token END,lease_until=CASE WHEN lease_token=$3 THEN NULL ELSE lease_until END WHERE identity_id=$1`, s.IdentityID, next, s.LeaseToken, safeError)
		if err != nil {
			return false, err
		}
	}
	if storedPhase != "terminal" && c.Kind == StockObservationKind {
		result := "previous_state_confirmed"
		if applied {
			result = "target_confirmed"
		}
		panel, marshalErr := json.Marshal(panelObservationAudit(c))
		if marshalErr != nil {
			return false, marshalErr
		}
		diff, marshalErr := json.Marshal(map[string]any{
			"identity_id": s.IdentityID,
			"attempt_id":  s.AttemptID,
			"result":      result,
			"panel":       json.RawMessage(panel),
		})
		if marshalErr != nil {
			return false, marshalErr
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'vpn_reconciliation',$2,'vpn_panel_reconciliation',$3,$4)`, uuid.NewString(), result, string(diff), now); err != nil {
			return false, err
		}
	}
	return applied, tx.Commit()
}

// The ordinary receipt covers the renewal's full interval. Its own period
// still starts at the old boundary, so future device accounting stays intact.
func confirmAppliedRenewal(ctx context.Context, tx *sql.Tx, renewal PeriodTerms, now time.Time) error {
	order := renewal.Period.Source.OrderID
	result, err := tx.ExecContext(ctx, `UPDATE orders o SET status='fulfilled',allowed_actions=ARRAY['view']
		FROM fulfillment_jobs j WHERE o.id=$1 AND o.user_id=$2 AND o.status='purchased_scheduled'
		AND j.order_id=o.id AND j.state='purchased_scheduled'`, order, renewal.OwnerID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE fulfillment_jobs SET state='applied',updated_at=$2
		WHERE order_id=$1 AND state='purchased_scheduled'`, order, now); err != nil {
		return err
	}
	return queuePaidActivationNotification(ctx, tx, order, renewal.OwnerID, renewal.Period.End)
}

// activationBoundary requires EVERY known old/new identity, not a caller-picked
// subset. Ordinary must be enabled; retired/unknown/bypass-without-quota must
// have their latest disabled target terminal. Native authority remains separate.
func (q *VPNQueue) activationBoundary(ctx context.Context, owner string, refresh bool) (ActivationBoundary, error) {
	return q.activationBoundaryMode(ctx, owner, refresh, "")
}

// Ordinary economic acknowledgement depends on direct only. Combined feed and
// native quota barriers keep the stricter all-identities boundary above.
func (q *VPNQueue) activationBoundaryMode(ctx context.Context, owner string, refresh bool, mode string) (ActivationBoundary, error) {
	if q.driver == nil || q.driver.Ready(ctx) != nil {
		return ActivationBoundary{}, ErrActivationProof
	}
	var terms EntitlementTerms
	var err error
	if refresh {
		terms, err = q.periods.ReadTerms(ctx, owner)
	} else {
		terms, err = q.readActivationTerms(ctx, owner)
	}
	if err != nil {
		return ActivationBoundary{}, err
	}
	return nativeActivationBoundary(ctx, q.periods.db, owner, terms, mode, q.policy.AcceptStockObservations)
}

// Shared proof validation for DB and a transaction-held feed snapshot.
type vpnBoundaryQueries interface {
	bypassQuery
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func nativeActivationBoundary(ctx context.Context, db vpnBoundaryQueries, owner string, terms EntitlementTerms, mode string, allowStock ...bool) (ActivationBoundary, error) {
	var err error
	if terms.AccountState != "enabled" || terms.Current == nil {
		return ActivationBoundary{}, ErrActivationProof
	}
	current := terms.Current
	b := ActivationBoundary{OwnerID: owner, PeriodID: current.ID, PolicyHash: current.PolicyHash, AnchorVersion: current.AnchorVersion, AccountRevision: terms.AccountRevision, Devices: terms.Devices, Start: current.Period.Start, End: current.Period.End}
	var epoch string
	var hold bool
	if err = db.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&epoch, &hold); err != nil || hold {
		return b, ErrActivationProof
	}
	rows, err := db.QueryContext(ctx, `SELECT r.state,p.desired_generation,p.applied_generation,p.desired,p.phase,p.applied_proof,a.phase,a.restore_epoch,a.identity_epoch,r.epoch FROM remote_identities r LEFT JOIN vpn_projection p ON p.identity_id=r.id LEFT JOIN vpn_write_attempts a ON a.id=p.last_attempt_id WHERE r.user_id=$1 AND ($2::text='' OR r.mode=$2) ORDER BY r.id`, owner, mode)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	count := 0
	ordinary := false
	for rows.Next() {
		var identityState, phase, attemptPhase, attemptEpoch string
		var desired, proof []byte
		var gen, applied, attemptIdentity, currentIdentity int64
		if err = rows.Scan(&identityState, &gen, &applied, &desired, &phase, &proof, &attemptPhase, &attemptEpoch, &attemptIdentity, &currentIdentity); err != nil {
			return b, ErrActivationProof
		}
		d, err := decodeVPN(desired)
		if err != nil {
			return b, err
		}
		var receipt VPNCompletion
		if json.Unmarshal(proof, &receipt) != nil || !receipt.ReadbackKnown || gen != applied || phase != "terminal" || attemptPhase != "terminal" || attemptEpoch != epoch || attemptIdentity != currentIdentity || d.IdentityEpoch != currentIdentity || d.RestoreEpoch != epoch || d.RecoveryHold || d.AccountGeneration != terms.Generation || d.AccountRevision != b.AccountRevision || d.PeriodID != b.PeriodID || d.AnchorVersion != b.AnchorVersion || d.PolicyHash != b.PolicyHash || d.CommonDevices != b.Devices || (!sameNative(d.Native, receipt.Observed) || !sameDeviceRegistry(d, receipt)) {
			return b, ErrActivationProof
		}
		if d.Mode == "ordinary" && identityState == "current" && d.Native.Enabled {
			ordinary = true
		}
		confirmed, valid := receipt.completedAt()
		if !valid || (receipt.Kind == StockObservationKind && !(len(allowStock) == 1 && allowStock[0])) {
			return b, ErrActivationProof
		}
		if confirmed.After(b.ConfirmedAt) {
			b.ConfirmedAt = confirmed
		}
		count++
	}
	if err = rows.Err(); err != nil {
		return b, err
	}
	if count == 0 || !ordinary || b.ConfirmedAt.IsZero() {
		return b, ErrActivationProof
	}
	return b, nil
}
func (q *VPNQueue) VerifyActivation(ctx context.Context, b ActivationBoundary) error {
	expected, err := q.activationBoundaryMode(ctx, b.OwnerID, false, "ordinary")
	if err != nil {
		return err
	}
	if expected.OwnerID != b.OwnerID || expected.PeriodID != b.PeriodID || expected.PolicyHash != b.PolicyHash || expected.AnchorVersion != b.AnchorVersion || expected.AccountRevision != b.AccountRevision || expected.Devices != b.Devices || !expected.Start.Equal(b.Start) || !expected.End.Equal(b.End) || !expected.ConfirmedAt.Equal(b.ConfirmedAt) {
		return ErrActivationProof
	}
	return nil
}
func (q *VPNQueue) ActivateIfReady(ctx context.Context, owner string) (bool, error) {
	terms, err := q.periods.ReadTerms(ctx, owner)
	if err != nil {
		return false, err
	}
	if terms.AccountState != "enabled" || terms.Current == nil || terms.Current.AppliedAnchorVersion == terms.Current.AnchorVersion {
		return false, nil
	}
	b, err := q.activationBoundaryMode(ctx, owner, false, "ordinary")
	if err != nil {
		return false, err
	}
	_, err = q.periods.ConfirmActivation(ctx, b)
	return err == nil, err
}

// CurrentReady is the combined source+native readiness view; a local active
// period alone is not proof of current restore/identity/native enforcement.
func (q *VPNQueue) CurrentReady(ctx context.Context, owner string) (bool, error) {
	terms, err := q.periods.ReadTerms(ctx, owner)
	if err != nil {
		return false, err
	}
	if terms.Current == nil || terms.AccountState != "enabled" || terms.Current.AppliedAnchorVersion != terms.Current.AnchorVersion {
		return false, nil
	}
	_, err = q.activationBoundary(ctx, owner, false)
	if err == ErrActivationProof {
		return false, nil
	}
	return err == nil, err
}

func (q *VPNQueue) readActivationTerms(ctx context.Context, owner string) (EntitlementTerms, error) {
	tx, err := q.periods.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return EntitlementTerms{}, err
	}
	defer tx.Rollback()
	v := EntitlementTerms{}
	err = tx.QueryRowContext(ctx, `SELECT u.access_state,u.revision,p.generation FROM users u JOIN account_entitlement_projection p ON p.user_id=u.id WHERE u.id=$1`, owner).Scan(&v.AccountState, &v.AccountRevision, &v.Generation)
	if err != nil {
		return v, err
	}
	now, clockErr := q.periods.transactionTime(ctx, tx)
	if clockErr != nil {
		return v, clockErr
	}
	periods, err := loadPeriods(ctx, tx, owner)
	if err != nil {
		return v, err
	}
	for _, p := range periods {
		if p.State != "cancelled" && !now.Before(p.Period.Start) && now.Before(p.Period.End) {
			copy := p
			v.Current = &copy
		}
	}
	if v.Current == nil {
		return v, ErrActivationProof
	}
	ledger, err := allocationLedger(ctx, tx, owner, now, periods)
	if err != nil {
		return v, err
	}
	v.Devices = ledger.CapAt(now)
	end := v.Current.Period.End
	v.Expiry = &end
	return v, tx.Commit()
}

// RevokeComplete considers all known identities, including retired ones. An
// empty/missing/unknown/stale row cannot prove physical revocation complete.
func (q *VPNQueue) RevokeComplete(ctx context.Context, owner string) (bool, error) {
	if q.driver == nil || q.driver.Ready(ctx) != nil {
		return false, ErrVPNUnavailable
	}
	if _, err := q.periods.ReadTerms(ctx, owner); err != nil {
		return false, err
	}
	var epoch string
	var hold bool
	if err := q.periods.db.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&epoch, &hold); err != nil {
		return false, err
	}
	if hold {
		return false, nil
	}
	rows, err := q.periods.db.QueryContext(ctx, `SELECT p.desired_generation,p.applied_generation,p.desired,p.phase,p.applied_proof,a.phase,a.restore_epoch,a.identity_epoch,r.epoch FROM remote_identities r LEFT JOIN vpn_projection p ON p.identity_id=r.id LEFT JOIN vpn_write_attempts a ON a.id=p.last_attempt_id WHERE r.user_id=$1`, owner)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var gen, applied, attemptIdentity, identityEpoch int64
		var raw, proof []byte
		var phase, attemptPhase, attemptEpoch string
		if err = rows.Scan(&gen, &applied, &raw, &phase, &proof, &attemptPhase, &attemptEpoch, &attemptIdentity, &identityEpoch); err != nil {
			return false, nil
		}
		d, e := decodeVPN(raw)
		if e != nil {
			return false, e
		}
		var receipt VPNCompletion
		if gen != applied || phase != "terminal" || attemptPhase != "terminal" || attemptEpoch != epoch || attemptIdentity != identityEpoch || d.RestoreEpoch != epoch || d.Native.Enabled || json.Unmarshal(proof, &receipt) != nil || !receipt.ReadbackKnown || (!sameNative(d.Native, receipt.Observed) || !sameDeviceRegistry(d, receipt)) {
			return false, nil
		}
		if _, valid := receipt.completedAt(); !valid || (receipt.Kind == StockObservationKind && !q.policy.AcceptStockObservations) {
			return false, nil
		}
		count++
	}
	return count > 0, rows.Err()
}
