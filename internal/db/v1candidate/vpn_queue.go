package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

var ErrVPNUnavailable = errors.New("native_terminal_capability_required")
var ErrVPNBusy = errors.New("remote_identity_write_unresolved")
var ErrVPNNoWork = errors.New("no_due_projection")
var ErrVPNStale = errors.New("stale_projection_lease")
var ErrVPNTerminal = errors.New("terminal_quiescence_and_readback_required")
var ErrVPNUnknown = errors.New("remote_outcome_unknown")
var ErrVPNPanelObservationUnavailable = errors.New("panel_observation_unavailable")
var ErrVPNStateConflict = errors.New("native_panel_state_conflict")
var ErrVPNBudget = errors.New("native_dispatch_budget_pending")
var ErrVPNPreflightNotDispatched = errors.New("native_panel_preflight_not_dispatched")

// VPNDiagnostic carries only a fixed, non-secret stage/category code.
type VPNDiagnostic string

func (d VPNDiagnostic) Error() string { return string(d) }

func vpnSafeDiagnostic(err error) string {
	var diagnostic VPNDiagnostic
	if errors.As(err, &diagnostic) {
		switch diagnostic {
		case "native_hwid_registry", "native_hwid_read_failed", "native_hwid_delete_unknown", "native_target_invalid", "native_panel_preflight_failed", "native_panel_preflight_not_dispatched", "native_panel_preflight_retries_exhausted", "native_patch_unknown", "native_observation_failed", "native_panel_state_conflict", "native_panel_stock_observation_disabled", "panel_read_timeout", "panel_read_connection", "panel_read_invalid_response", "panel_read_identity_mismatch", "panel_read_other", "panel_read_authorization_config":
			return string(diagnostic)
		}
		code := string(diagnostic)
		for _, prefix := range []string{"panel_read_http_", "panel_read_authorization_", "reconcile_panel_read_http_", "reconcile_panel_read_authorization_"} {
			if strings.HasPrefix(code, prefix) {
				status, err := strconv.Atoi(strings.TrimPrefix(code, prefix))
				if err == nil && status >= 100 && status <= 599 {
					return code
				}
			}
		}
		if strings.HasPrefix(code, "reconcile_panel_read_") {
			return code
		}
	}
	return "remote_outcome_unknown"
}

// A driver is server-bound. VerifyCompletion authenticates its receipt locally.
// Strict mode requires terminal evidence. Explicit owner-waived stock mode uses
// observation-only receipts instead; Ready never upgrades these to terminal ACK.
// Enabled completion also authenticates the exact registry revision/hash and
// shared subscription admission across both projections. Copied VLESS use is
// outside the accepted HWID model; separate numeric caps remain insufficient.
// Nil closes writes; fixtures prove no Native.
type VPNDriver interface {
	Ready(context.Context) error
	Write(context.Context, VPNWriteScope) (VPNCompletion, error)
	// Resolve observes/drains this exact old attempt; it must never re-dispatch
	// its write. In particular it may be called after a restore epoch change.
	Resolve(context.Context, VPNWriteScope) (VPNCompletion, error)
	VerifyCompletion(VPNWriteScope, VPNCompletion) error
}

// Optional server-bound scheduling reserve. It describes local call limits,
// never a remote capability, successful write or terminal acknowledgement.
type VPNDispatchBudget interface{ DispatchBudget() time.Duration }

// VPNCurrentTargetResolver is the explicitly owner-authorized T-092 path for
// resolving an old unknown attempt against two exact reads of the CURRENT
// canonical target. It records the accepted stock observation; it does not
// claim that Remnawave/Node work is quiescent or terminal.
type VPNCurrentTargetResolver interface {
	ResolveCurrent(context.Context, VPNWriteScope, VPNDesired) (VPNCompletion, error)
}

// VPNCurrentStateObserver reads a stable Panel snapshot for a fenced unknown
// attempt. The receipt is an observation only; RunOnce decides whether it is
// the current target, the last confirmed target, or a real conflict.
type VPNCurrentStateObserver interface {
	ObserveCurrent(context.Context, VPNWriteScope, VPNDesired) (VPNCompletion, error)
}

type VPNStockResolution struct {
	IdentityID       string    `json:"identity_id"`
	AttemptID        string    `json:"attempt_id"`
	Mode             string    `json:"mode"`
	Desired          int64     `json:"desired_generation,string"`
	Applied          int64     `json:"applied_generation,string"`
	ObservedAt       time.Time `json:"observed_at"`
	ProofKind        string    `json:"proof_kind"`
	QuiescenceProven bool      `json:"quiescence_proven"`
}
type VPNWriteScope struct {
	OwnerID, IdentityID, AttemptID, LeaseToken, RestoreEpoch string
	IdentityEpoch, Generation                                int64
	Desired                                                  VPNDesired
	CurrentDesired                                           VPNDesired
	CurrentGeneration                                        int64
	LastSafeError                                            string
	PreviousObserved                                         *VPNNativeTarget
	PreviousObservedStatus                                   string
	PreviousRegistryRevision                                 int64
	PreviousRegistryHash                                     string
	CurrentObservation                                       *VPNCompletion
	StartedAt                                                time.Time
	snapshotHash                                             string
	resolution                                               bool
}
type VPNCompletion struct {
	// This flag alone grants nothing: VerifyCompletion authenticates the receipt
	// basis. Stock observations require explicit queue opt-in; terminal failures
	// may have no read-back.
	RegistryRevision int64           `json:"registry_revision,string"`
	RegistryHash     string          `json:"registry_hash"`
	ReadbackKnown    bool            `json:"readback_known"`
	Kind             string          `json:"kind"`
	Reference        string          `json:"reference"`
	TerminalAt       time.Time       `json:"terminal_at"`
	ObservedAt       time.Time       `json:"observed_at"`
	Observed         VPNNativeTarget `json:"observed"`
	ObservedStatus   string          `json:"observed_status,omitempty"`
	// StockObservedAt explicitly records the owner-accepted control-plane model.
	// TerminalAt MUST be zero for this receipt; it proves no Node ACK/quiescence.
	StockObservedAt time.Time `json:"stock_observed_at,omitempty"`
}
type VPNQueuePolicy struct {
	Lease, RetryDelay       time.Duration
	AcceptStockObservations bool
}

const StockObservationKind = "stock_panel_observation_accepted_risk"

func (c VPNCompletion) completedAt() (time.Time, bool) {
	if c.Kind == StockObservationKind {
		return c.StockObservedAt, c.TerminalAt.IsZero() && !c.StockObservedAt.IsZero() && c.ReadbackKnown && c.ObservedAt.Equal(c.StockObservedAt)
	}
	return c.TerminalAt, c.StockObservedAt.IsZero() && !c.TerminalAt.IsZero()
}

type VPNQueue struct {
	periods *PeriodAllocator
	policy  VPNQueuePolicy
	driver  VPNDriver
}

func NewVPNQueue(ctx context.Context, a *PeriodAllocator, policy VPNQueuePolicy, driver VPNDriver) (*VPNQueue, error) {
	if a == nil || a.activation != nil || policy.Lease <= 0 || policy.Lease%time.Microsecond != 0 || policy.RetryDelay <= 0 || policy.RetryDelay%time.Microsecond != 0 {
		return nil, ErrVPNUnavailable
	}
	if d, ok := driver.(*RestoreVPNDriver); ok && (d == nil || d.source == nil || d.source.db != a.db) {
		return nil, ErrVPNUnavailable
	}
	if err := Verify(ctx, a.db, Fingerprint()); err != nil {
		return nil, err
	}
	q := &VPNQueue{a, policy, driver}
	a.activation = q
	return q, nil
}
func (q *VPNQueue) owner(ctx context.Context, identity string) (string, error) {
	if !validCatalogID(identity) {
		return "", ErrVPNStale
	}
	var owner string
	err := q.periods.db.QueryRowContext(ctx, `SELECT user_id FROM remote_identities WHERE id=$1`, identity).Scan(&owner)
	return owner, err
}
func decodeVPN(raw []byte) (VPNDesired, error) {
	var d VPNDesired
	err := json.Unmarshal(raw, &d)
	if err != nil || d.Version != 1 || !validCatalogID(d.OwnerID) || d.IdentityEpoch <= 0 {
		return d, ErrVPNStale
	}
	return d, nil
}

// Claim is used by both the fast path and worker. It reloads source rights under
// the account lock and commits the attempt BEFORE a possible external write.
// Expired lease on an open attempt means RESOLVE, never a new write.
func (q *VPNQueue) Claim(ctx context.Context, identity string) (VPNWriteScope, error) {
	if q.driver == nil || q.driver.Ready(ctx) != nil {
		return VPNWriteScope{}, ErrVPNUnavailable
	}
	owner, err := q.owner(ctx, identity)
	if err != nil {
		return VPNWriteScope{}, err
	}
	tx, state, _, now, err := q.periods.begin(ctx, owner)
	if err != nil {
		return VPNWriteScope{}, err
	}
	defer tx.Rollback()
	if _, err = q.periods.refresh(ctx, tx, owner, state, now); err != nil {
		return VPNWriteScope{}, err
	}
	finish := func(scope VPNWriteScope, decision error) (VPNWriteScope, error) {
		if err := tx.Commit(); err != nil {
			return scope, err
		}
		return scope, decision
	}
	var desiredRaw []byte
	var desiredGen, applied int64
	var last sql.NullString
	var lastError sql.NullString
	var leaseUntil sql.NullTime
	var due time.Time
	var appliedProof []byte
	err = tx.QueryRowContext(ctx, `SELECT desired_generation,applied_generation,desired,last_attempt_id,last_safe_error,lease_until,next_attempt_at,applied_proof FROM vpn_projection WHERE identity_id=$1 FOR UPDATE`, identity).Scan(&desiredGen, &applied, &desiredRaw, &last, &lastError, &leaseUntil, &due, &appliedProof)
	if err != nil {
		return VPNWriteScope{}, err
	}
	if due.After(now) || (leaseUntil.Valid && leaseUntil.Time.After(now)) {
		return finish(VPNWriteScope{}, ErrVPNBusy)
	}
	d, err := decodeVPN(desiredRaw)
	if err != nil {
		return VPNWriteScope{}, err
	}
	scope := VPNWriteScope{OwnerID: owner, IdentityID: identity, LeaseToken: uuid.NewString(), CurrentDesired: d, CurrentGeneration: desiredGen, LastSafeError: lastError.String}
	if len(appliedProof) > 0 {
		var prior VPNCompletion
		if json.Unmarshal(appliedProof, &prior) == nil && prior.ReadbackKnown {
			observed := prior.Observed
			scope.PreviousObserved = &observed
			scope.PreviousObservedStatus = prior.ObservedStatus
			scope.PreviousRegistryRevision = prior.RegistryRevision
			scope.PreviousRegistryHash = prior.RegistryHash
			if scope.PreviousObservedStatus == "" {
				if observed.Enabled {
					scope.PreviousObservedStatus = "ACTIVE"
				} else {
					scope.PreviousObservedStatus = "DISABLED"
				}
			}
		}
	}
	if last.Valid {
		var phase string
		var prior []byte
		err = tx.QueryRowContext(ctx, `SELECT id,restore_epoch,identity_epoch,generation,desired,started_at,phase FROM vpn_write_attempts WHERE id=$1 AND identity_id=$2`, last.String, identity).Scan(&scope.AttemptID, &scope.RestoreEpoch, &scope.IdentityEpoch, &scope.Generation, &prior, &scope.StartedAt, &phase)
		if err != nil {
			return scope, err
		}
		if phase == "unknown" && isKnownPreflightNoDispatch(lastError.String) {
			// The durable preflight diagnostic was written only on the code path
			// before UpdateUser/DisableUser is called. Close this local attempt with
			// an explicit no-dispatch proof; this is not a remote terminal receipt
			// and must never be used to resolve an ambiguous PATCH.
			if err = q.closePreflightNoDispatchTx(ctx, tx, scope, lastError.String, now); err != nil {
				return VPNWriteScope{}, err
			}
			return finish(VPNWriteScope{}, ErrVPNBusy)
		}
		if phase != "terminal" {
			scope.Desired, err = decodeVPN(prior)
			if err != nil {
				return scope, err
			}
			scope.snapshotHash = decreaseHash(scope.Desired)
			scope.resolution = true
		}
	}
	if !scope.resolution {
		scope.Generation = desiredGen
		if applied == desiredGen {
			return finish(scope, ErrVPNNoWork)
		}
		var currentEpoch string
		var hold bool
		if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&currentEpoch, &hold); err != nil {
			return finish(scope, ErrVPNUnavailable)
		}
		if hold || d.RecoveryHold || d.RestoreEpoch != currentEpoch {
			return finish(scope, ErrVPNUnavailable)
		}
		scope.AttemptID = uuid.NewString()
		scope.RestoreEpoch = currentEpoch
		scope.IdentityEpoch = d.IdentityEpoch
		scope.Generation = desiredGen
		scope.Desired = d
		scope.StartedAt = now
		scope.snapshotHash = decreaseHash(d)
		_, err = tx.ExecContext(ctx, `INSERT INTO vpn_write_attempts(id,identity_id,restore_epoch,identity_epoch,generation,desired,phase,started_at) VALUES($1,$2,$3,$4,$5,$6,'inflight',$7)`, scope.AttemptID, identity, scope.RestoreEpoch, scope.IdentityEpoch, scope.Generation, string(desiredRaw), now)
		if err != nil {
			return scope, err
		}
	}
	phase := "inflight"
	if scope.resolution {
		phase = "unknown"
	}
	_, err = tx.ExecContext(ctx, `UPDATE vpn_projection SET last_attempt_id=$2,phase=$3,lease_token=$4,lease_until=$5,
 last_safe_error=CASE WHEN $3='unknown' THEN last_safe_error ELSE NULL END WHERE identity_id=$1`, identity, scope.AttemptID, phase, scope.LeaseToken, now.Add(q.policy.Lease))
	if err != nil {
		return scope, err
	}
	return scope, tx.Commit()
}
func (q *VPNQueue) Unknown(ctx context.Context, s VPNWriteScope) error {
	return q.unknown(ctx, s, "remote_outcome_unknown")
}

// SupportsCurrentTargetResolution exposes only the explicitly accepted stock
// observation capability. It does not imply terminal Panel/Node proof.
func (q *VPNQueue) SupportsCurrentTargetResolution() bool {
	if q == nil || !q.policy.AcceptStockObservations {
		return false
	}
	_, ok := q.driver.(VPNCurrentTargetResolver)
	return ok
}

func (q *VPNQueue) unknown(ctx context.Context, s VPNWriteScope, code string) error {
	tx, _, _, now, err := q.periods.begin(ctx, s.OwnerID)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw []byte
	var phase string
	err = tx.QueryRowContext(ctx, `SELECT desired,phase FROM vpn_write_attempts WHERE id=$1 AND identity_id=$2 AND restore_epoch=$3 AND identity_epoch=$4 AND generation=$5 FOR UPDATE`, s.AttemptID, s.IdentityID, s.RestoreEpoch, s.IdentityEpoch, s.Generation).Scan(&raw, &phase)
	if err != nil {
		return err
	}
	d, err := decodeVPN(raw)
	if err != nil || decreaseHash(d) != s.snapshotHash {
		return ErrVPNStale
	}
	if phase == "terminal" {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE vpn_write_attempts SET phase='unknown' WHERE id=$1`, s.AttemptID); err != nil {
		return err
	}
	next := now.Add(q.policy.RetryDelay)
	if s.resolution {
		var retries int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM admin_audit WHERE action='vpn_panel_reconciliation' AND safe_diff->>'attempt_id'=$1`, s.AttemptID).Scan(&retries); err != nil {
			return err
		}
		// Retry quickly during short outages, then continue automatically at a
		// bounded cadence. A prolonged Panel outage never requires an operator
		// merely to request the same read again.
		delays := []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second, 2 * time.Minute, 5 * time.Minute, 15 * time.Minute}
		next = now.Add(delays[min(retries, len(delays)-1)])
		var observation any
		if s.CurrentObservation != nil && s.CurrentObservation.ReadbackKnown {
			raw, marshalErr := json.Marshal(panelObservationAudit(*s.CurrentObservation))
			if marshalErr != nil {
				return marshalErr
			}
			observation = string(raw)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at)
 VALUES($1,'vpn_reconciliation',$2,'vpn_panel_reconciliation',jsonb_build_object('identity_id',$3::text,'attempt_id',$4::text,'result',$5::text,'retry',$6::integer,'next_check_at',$7::text,'panel',COALESCE($8::jsonb,'null'::jsonb)),$9)`, uuid.NewString(), code, s.IdentityID, s.AttemptID, reconciliationResult(code), retries+1, next.UTC().Format(time.RFC3339Nano), observation, now); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE vpn_projection SET phase='unknown',next_attempt_at=$3,
 last_safe_error=CASE WHEN phase='unknown' AND $4='remote_outcome_unknown' AND last_safe_error IS NOT NULL THEN last_safe_error ELSE $4 END,
 lease_token=CASE WHEN lease_token=$5 THEN NULL ELSE lease_token END,lease_until=CASE WHEN lease_token=$5 THEN NULL ELSE lease_until END
 WHERE identity_id=$1 AND last_attempt_id=$2`, s.IdentityID, s.AttemptID, next, code, s.LeaseToken)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func reconciliationResult(code string) string {
	switch {
	case strings.HasPrefix(code, "panel_read_"), strings.HasPrefix(code, "reconcile_panel_read_"):
		return "panel_unavailable"
	case code == "native_panel_state_conflict":
		return "state_conflict"
	case code == "native_panel_stock_observation_disabled":
		return "stock_observation_disabled"
	default:
		return "unknown"
	}
}

func reconciliationDiagnostic(code string) string {
	if strings.HasPrefix(code, "panel_read_") {
		return "reconcile_" + code
	}
	return code
}

// Persist only an allowlisted control-plane snapshot; never provider payloads,
// credentials, URLs, usernames or raw SDK errors.
func panelObservationAudit(c VPNCompletion) map[string]any {
	var devices, expiry, quota any
	if c.Observed.Devices != nil {
		devices = *c.Observed.Devices
	}
	if c.Observed.Expiry != nil && !c.Observed.Expiry.IsZero() {
		expiry = c.Observed.Expiry.UTC().Format(time.RFC3339)
	}
	if c.Observed.TrafficLimitBytes != nil {
		quota = *c.Observed.TrafficLimitBytes
	}
	return map[string]any{"status": c.ObservedStatus, "enabled": c.Observed.Enabled, "devices": devices, "expiry": expiry, "traffic_limit_bytes": quota, "traffic_strategy": c.Observed.TrafficStrategy, "squad_count": len(c.Observed.Squads), "observed_at": c.ObservedAt.UTC().Format(time.RFC3339Nano)}
}

const preflightNoDispatchProof = "native_panel_patch_not_dispatched"

func isKnownPreflightNoDispatch(code string) bool {
	switch code {
	case "native_hwid_registry", "native_hwid_read_failed", "native_panel_preflight_failed", "native_panel_preflight_not_dispatched", preflightNoDispatchProof:
		return true
	default:
		return strings.HasPrefix(code, "panel_read_")
	}
}

// Close an attempt only when execution evidence establishes that the Panel
// write call was never entered. The rolling 24-hour budget permits at most
// five automatic attempts per identity/generation, with increasing delays.
// This proof closes our local attempt; it says nothing about remote state.
func (q *VPNQueue) closePreflightNoDispatch(ctx context.Context, s VPNWriteScope, code string) error {
	tx, _, _, now, err := q.periods.begin(ctx, s.OwnerID)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = q.closePreflightNoDispatchTx(ctx, tx, s, code, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (q *VPNQueue) closePreflightNoDispatchTx(ctx context.Context, tx *sql.Tx, s VPNWriteScope, code string, now time.Time) error {
	if !isKnownPreflightNoDispatch(code) {
		return ErrVPNStale
	}
	var phase string
	err := tx.QueryRowContext(ctx, `SELECT phase FROM vpn_write_attempts WHERE id=$1 AND identity_id=$2 AND restore_epoch=$3 AND identity_epoch=$4 AND generation=$5 FOR UPDATE`, s.AttemptID, s.IdentityID, s.RestoreEpoch, s.IdentityEpoch, s.Generation).Scan(&phase)
	if err != nil {
		return err
	}
	if phase == "terminal" {
		return nil
	}
	if phase != "inflight" && phase != "unknown" {
		return ErrVPNStale
	}
	proof, _ := json.Marshal(map[string]string{"kind": preflightNoDispatchProof, "diagnostic": code, "closed_at": now.UTC().Format(time.RFC3339Nano)})
	if _, err = tx.ExecContext(ctx, `UPDATE vpn_write_attempts SET phase='terminal',terminal_at=$2,terminal_proof=$3 WHERE id=$1`, s.AttemptID, now, string(proof)); err != nil {
		return err
	}
	var recent int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM vpn_write_attempts WHERE identity_id=$1 AND generation=$2 AND phase='terminal' AND terminal_proof->>'kind'=$3 AND terminal_at > $4`, s.IdentityID, s.Generation, preflightNoDispatchProof, now.Add(-24*time.Hour)).Scan(&recent)
	if err != nil {
		return err
	}
	delay := []time.Duration{5 * time.Second, 25 * time.Second, 125 * time.Second, 625 * time.Second, 24 * time.Hour}[min(recent, 5)-1]
	message := code
	if recent >= 5 {
		message = "native_panel_preflight_retries_exhausted"
	}
	_, err = tx.ExecContext(ctx, `UPDATE vpn_projection SET phase='terminal',lease_token=NULL,lease_until=NULL,next_attempt_at=$3,last_safe_error=$4 WHERE identity_id=$1 AND last_attempt_id=$2`, s.IdentityID, s.AttemptID, now.Add(delay), message)
	return err
}

func supportsCurrentStateObservation(driver VPNDriver) bool {
	if capability, ok := driver.(interface{ SupportsCurrentStateObservation() bool }); ok {
		return capability.SupportsCurrentStateObservation()
	}
	_, ok := driver.(VPNCurrentStateObserver)
	return ok
}

func (q *VPNQueue) RunOnce(ctx context.Context, identity string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if bounded, ok := q.driver.(VPNDispatchBudget); ok {
		reserve := bounded.DispatchBudget()
		if reserve < 0 {
			return false, ErrVPNUnavailable
		}
		if deadline, limited := ctx.Deadline(); limited && reserve > 0 && time.Until(deadline) <= reserve {
			// Leave the identity unclaimed. Cutting off an already dispatched stock
			// write would correctly become unknown, which cannot be replayed.
			return false, ErrVPNBudget
		}
	}
	scope, err := q.Claim(ctx, identity)
	if errors.Is(err, ErrVPNNoWork) {
		persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return false, q.finishSource(persist, scope.OwnerID, identity, scope.Generation)
	}
	if err != nil {
		return false, err
	}
	var result VPNCompletion
	if scope.resolution {
		if observer, ok := q.driver.(VPNCurrentStateObserver); ok && supportsCurrentStateObservation(q.driver) && q.policy.AcceptStockObservations {
			result, err = observer.ObserveCurrent(ctx, scope, scope.CurrentDesired)
			if err == nil {
				scope.CurrentObservation = &result
				// Disable only changes status. Panel preserves expiry, devices,
				// squads and quota; those fields are not part of a disabled target.
				matchesDesired := result.ReadbackKnown && sameDeviceRegistry(scope.CurrentDesired, result) && observedStatusMatches(result.ObservedStatus, scope.CurrentDesired.Native.Enabled) && sameNative(result.Observed, scope.CurrentDesired.Native)
				if matchesDesired {
					// Complete below using the explicit stock-observation receipt. It
					// records Panel state only, never Node ACK/quiescence.
				} else if scope.LastSafeError == "native_observation_failed" && previousStateMatches(scope, result) {
					// Apply returned success on this path, but its readback failed.
					// Stable proof of the unchanged confirmed state closes that old
					// attempt. The next queue turn preflights and writes CURRENT desired.
				} else {
					err = VPNDiagnostic("native_panel_state_conflict")
				}
			} else {
				err = VPNDiagnostic(reconciliationDiagnostic(vpnSafeDiagnostic(err)))
			}
		} else if supportsCurrentStateObservation(q.driver) {
			err = VPNDiagnostic("native_panel_stock_observation_disabled")
		} else {
			result, err = q.driver.Resolve(ctx, scope)
		}
	} else {
		result, err = q.driver.Write(ctx, scope)
	}
	// A canceled caller is not a canceled remote operation. Persist boundedly,
	// without leaking a transport error/body/URL or retrying the write.
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err != nil {
		if isKnownPreflightNoDispatch(vpnSafeDiagnostic(err)) {
			if e := q.closePreflightNoDispatch(persist, scope, vpnSafeDiagnostic(err)); e != nil {
				return false, e
			}
			return false, ErrVPNPreflightNotDispatched
		}
		code := vpnSafeDiagnostic(err)
		if errors.Is(err, ErrVPNUnknown) {
			code = "remote_outcome_unknown"
		}
		if e := q.unknown(persist, scope, code); e != nil {
			return false, e
		}
		return false, ErrVPNUnknown
	}
	if scope.resolution && result.Kind == StockObservationKind && (!result.ReadbackKnown || !q.policy.AcceptStockObservations) {
		if e := q.unknown(persist, scope, "native_panel_stock_observation_disabled"); e != nil {
			return false, e
		}
		return false, ErrVPNUnknown
	}
	if scope.resolution && result.Kind == StockObservationKind && !observedStatusMatches(result.ObservedStatus, result.Observed.Enabled) {
		if e := q.unknown(persist, scope, "native_panel_state_conflict"); e != nil {
			return false, e
		}
		return false, ErrVPNUnknown
	}
	applied, err := q.Complete(persist, scope, result)
	if err != nil {
		if e := q.Unknown(persist, scope); e != nil {
			return false, e
		}
		return false, err
	}
	if applied {
		if e := q.finishSource(persist, scope.OwnerID, identity, scope.Generation); e != nil {
			return true, e
		}
	}
	return applied, nil
}

func observedStatusMatches(status string, enabled bool) bool {
	if enabled {
		return status == "ACTIVE"
	}
	return status == "DISABLED"
}

func sameNativeStrict(a, b VPNNativeTarget) bool {
	if a.Enabled != b.Enabled {
		return false
	}
	if (a.Devices == nil) != (b.Devices == nil) || (a.Devices != nil && *a.Devices != *b.Devices) {
		return false
	}
	if (a.Expiry == nil) != (b.Expiry == nil) || (a.Expiry != nil && !a.Expiry.Equal(*b.Expiry)) {
		return false
	}
	if (a.TrafficLimitBytes == nil) != (b.TrafficLimitBytes == nil) || (a.TrafficLimitBytes != nil && *a.TrafficLimitBytes != *b.TrafficLimitBytes) || a.TrafficStrategy != b.TrafficStrategy {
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

func previousStateMatches(s VPNWriteScope, c VPNCompletion) bool {
	return s.PreviousObserved != nil && s.PreviousRegistryRevision == s.CurrentDesired.RegistryRevision && s.PreviousRegistryHash == s.CurrentDesired.RegistryHash && c.RegistryRevision == s.PreviousRegistryRevision && c.RegistryHash == s.PreviousRegistryHash && c.ReadbackKnown && c.ObservedStatus == s.PreviousObservedStatus && sameNativeStrict(c.Observed, *s.PreviousObserved)
}

// ResolveUnknownWithCurrentObservation is not a replay. It is owner-invoked
// under the T-092 accepted-risk model: read the latest absolute target twice
// from the pinned Panel identity, close only the old local attempt with an
// explicitly stock-observation proof, and leave any newer generation queued
// for its ordinary worker pass. A mismatch/error keeps the attempt unknown.
func (q *VPNQueue) ResolveUnknownWithCurrentObservation(ctx context.Context, owner, identity, attempt string, generation int64) (VPNStockResolution, error) {
	out := VPNStockResolution{IdentityID: identity, AttemptID: attempt, ProofKind: StockObservationKind, QuiescenceProven: false}
	if q == nil || q.driver == nil || !q.policy.AcceptStockObservations || !validCatalogID(owner) || !validCatalogID(identity) || !validCatalogID(attempt) || generation < 1 {
		return out, ErrVPNUnavailable
	}
	resolver, ok := q.driver.(VPNCurrentTargetResolver)
	if !ok {
		return out, ErrVPNUnavailable
	}
	// Make this explicit administrative resolution immediately eligible without
	// changing the unknown attempt, target, generation, or remote state.
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var currentGeneration int64
	err := q.periods.db.QueryRowContext(ctx, `SELECT p.desired_generation FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id JOIN vpn_write_attempts a ON a.id=p.last_attempt_id AND a.identity_id=p.identity_id WHERE r.id=$1 AND r.user_id=$2 AND p.phase='unknown' AND a.phase='unknown' AND a.id=$3 AND p.desired_generation=$4`, identity, owner, attempt, generation).Scan(&currentGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		var proofRaw []byte
		var latest int64
		var mode string
		e := q.periods.db.QueryRowContext(ctx, `SELECT p.desired_generation,p.applied_generation,r.mode,a.terminal_proof FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id JOIN vpn_write_attempts a ON a.id=$3 AND a.identity_id=p.identity_id WHERE p.identity_id=$1 AND r.user_id=$2 AND p.desired_generation=$4 AND a.phase='terminal' AND a.terminal_proof->>'kind'=$5`, identity, owner, attempt, generation, StockObservationKind).Scan(&latest, &out.Applied, &mode, &proofRaw)
		if e == nil {
			var proof VPNCompletion
			if json.Unmarshal(proofRaw, &proof) == nil && proof.Kind == StockObservationKind && !proof.StockObservedAt.IsZero() && proof.TerminalAt.IsZero() {
				out.Mode, out.Desired, out.ObservedAt = mode, latest, proof.StockObservedAt.UTC()
				return out, nil
			}
		}
		return out, ErrVPNStale
	}
	if err != nil || currentGeneration != generation {
		return out, ErrVPNStale
	}
	now, err := q.periods.readTime(ctx)
	if err != nil {
		return out, err
	}
	result, err := q.periods.db.ExecContext(ctx, `UPDATE vpn_projection p SET next_attempt_at=$5 FROM remote_identities r,vpn_write_attempts a WHERE p.identity_id=$1 AND r.id=p.identity_id AND r.user_id=$2 AND p.last_attempt_id=$3 AND a.id=$3 AND a.identity_id=p.identity_id AND a.phase='unknown' AND p.phase='unknown' AND p.desired_generation=$4`, identity, owner, attempt, generation, now)
	if err != nil {
		return out, err
	}
	if n, e := result.RowsAffected(); e != nil || n != 1 {
		return out, ErrVPNStale
	}
	scope, err := q.Claim(ctx, identity)
	if err != nil {
		return out, err
	}
	if !scope.resolution || scope.OwnerID != owner || scope.IdentityID != identity || scope.AttemptID != attempt {
		return out, ErrVPNStale
	}
	var latestRaw []byte
	err = q.periods.db.QueryRowContext(ctx, `SELECT p.desired_generation,p.desired FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE p.identity_id=$1 AND r.user_id=$2 AND p.last_attempt_id=$3 AND p.phase='unknown' AND p.lease_token=$4 AND p.lease_until>$5`, identity, owner, attempt, scope.LeaseToken, now).Scan(&out.Desired, &latestRaw)
	if err != nil {
		_ = q.unknown(ctx, scope, "remote_outcome_unknown")
		return out, ErrVPNStale
	}
	latest, err := decodeVPN(latestRaw)
	if err != nil || latest.OwnerID != owner || latest.Mode != scope.Desired.Mode || latest.RemoteRef != scope.Desired.RemoteRef || latest.IdentityEpoch != scope.IdentityEpoch || latest.RestoreEpoch != scope.RestoreEpoch || latest.RecoveryHold {
		_ = q.unknown(ctx, scope, "remote_outcome_unknown")
		return out, ErrVPNStale
	}
	completion, err := resolver.ResolveCurrent(ctx, scope, latest)
	if err != nil {
		diagnostic := vpnSafeDiagnostic(err)
		_ = q.unknown(ctx, scope, diagnostic)
		if strings.HasPrefix(diagnostic, "panel_read_") {
			return out, ErrVPNPanelObservationUnavailable
		}
		if diagnostic == "native_observation_failed" || diagnostic == "native_panel_state_conflict" {
			return out, ErrVPNStateConflict
		}
		return out, ErrVPNUnknown
	}
	_, err = q.Complete(ctx, scope, completion)
	if err != nil {
		_ = q.unknown(ctx, scope, "remote_outcome_unknown")
		return out, err
	}
	out.Mode = latest.Mode
	if err = q.periods.db.QueryRowContext(ctx, `SELECT desired_generation,applied_generation FROM vpn_projection WHERE identity_id=$1`, identity).Scan(&out.Desired, &out.Applied); err != nil {
		return out, err
	}
	out.ObservedAt = completion.StockObservedAt.UTC()
	return out, nil
}

// Source acknowledgement retry shares the same durable row; a transient SQL
// error after native completion cannot strand access_pending without work.
func (q *VPNQueue) finishSource(ctx context.Context, owner, identity string, generation int64) error {
	_, err := q.ActivateIfReady(ctx, owner)
	now, clockErr := q.periods.readTime(ctx)
	if clockErr != nil {
		return clockErr
	}
	if err == nil {
		_, err = q.periods.db.ExecContext(ctx, `UPDATE vpn_projection SET last_safe_error=NULL WHERE identity_id=$1 AND desired_generation=$2 AND applied_generation=$2 AND last_safe_error='source_activation_pending'`, identity, generation)
		return err
	}
	_, saved := q.periods.db.ExecContext(ctx, `UPDATE vpn_projection SET next_attempt_at=$2 WHERE identity_id=$1 AND desired_generation=$3 AND last_safe_error='source_activation_pending'`, identity, now.Add(q.policy.RetryDelay), generation)
	if saved != nil {
		return saved
	}
	if errors.Is(err, ErrActivationProof) {
		return nil
	}
	return err
}
func (q *VPNQueue) Due(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 || limit > 100 {
		return nil, ErrVPNNoWork
	}
	now, clockErr := q.periods.readTime(ctx)
	if clockErr != nil {
		return nil, clockErr
	}
	return q.dueAtExcluded(ctx, now, limit, []string{})
}

// A fixed sweep cutoff plus visited IDs prevents retries/budget failures from
// starving later due rows. Existing oldest_due_at is never rewritten here.
func (q *VPNQueue) dueAtExcluded(ctx context.Context, now time.Time, limit int, visited []string) ([]string, error) {
	if visited == nil {
		visited = []string{}
	}
	rows, err := q.periods.db.QueryContext(ctx, `SELECT identity_id FROM vpn_projection WHERE NOT(identity_id=ANY($3::uuid[])) AND next_attempt_at<=$1 AND (lease_until IS NULL OR lease_until<=$1) AND (desired_generation>applied_generation OR last_safe_error='source_activation_pending' OR (safety_due_at<=$1 AND desired->'native'->>'enabled'='true')) ORDER BY (desired_generation>applied_generation) DESC,oldest_due_at,identity_id LIMIT $2`, now, limit, pq.Array(visited))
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

// This is an explicit queue policy, never inferred from a matching GET.
func (a *PeriodAllocator) acceptStockObservations() bool {
	if a == nil {
		return false
	}
	q, ok := a.activation.(*VPNQueue)
	return ok && q != nil && q.policy.AcceptStockObservations
}
