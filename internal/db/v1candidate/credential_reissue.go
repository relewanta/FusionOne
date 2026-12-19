package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
	"strings"
	"time"
)

// EnsureDisabled must resolve its stable identity/ownership key BEFORE create,
// including a prior lost reply. No credentials, subscriptions or squads may be
// enabled here. VerifyDisabled authenticates supported ownership/quiescence;
// an API status or client boolean alone cannot supply this authority.
type CredentialProvisioner interface {
	Ready(context.Context) error
	EnsureDisabled(context.Context, CredentialProvisionScope) (CredentialProvisioned, error)
	VerifyDisabled(CredentialProvisionScope, CredentialProvisioned) error
}
type CredentialProvisionScope struct {
	CommandID, OwnerID, RestoreEpoch, IdentityID, Mode string
	Epoch                                              int64
}
type CredentialProvisioned struct {
	RemoteRef, Reference string
	seal                 [32]byte
}
type credentialReplacement struct {
	OwnerID      string                     `json:"owner_id"`
	RestoreEpoch string                     `json:"restore_epoch"`
	Old          []revokeIdentity           `json:"old"`
	New          []CredentialProvisionScope `json:"new"`
}

func (s *CredentialRevoke) WithProvisioner(p CredentialProvisioner) (*CredentialRevoke, error) {
	if p == nil {
		return nil, ErrVPNUnavailable
	}
	clone := *s
	clone.provisioner = p
	return &clone, nil
}
func replacementID(command, stage string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:credential-reissue:"+command+":"+stage)).String()
}
func (s *CredentialRevoke) reissueBarrier(ctx context.Context, tx *sql.Tx, owner, command string) (revokeIntent, error) {
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1 AND action='credential_retired'`, replacementRetireID(command)).Scan(&raw); err != nil {
		return revokeIntent{}, ErrVPNTerminal
	}
	var intent revokeIntent
	if json.Unmarshal(raw, &intent) != nil || intent.OwnerID != owner || len(intent.Identities) == 0 {
		return intent, ErrVPNStale
	}
	var epoch string
	var hold bool
	if err := tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&epoch, &hold); err != nil || hold || epoch != intent.RestoreEpoch {
		return intent, ErrVPNUnavailable
	}
	if s.q.periods.quota != nil {
		counter, err := readCounter(ctx, tx, owner)
		if err != nil {
			return intent, err
		}
		if !counter.Closed {
			return intent, ErrQuotaBarrier
		}
	}
	for _, old := range intent.Identities {
		var state string
		var generation int64
		var open bool
		if err := tx.QueryRowContext(ctx, `SELECT state,epoch FROM remote_identities WHERE id=$1 AND user_id=$2`, old.ID, owner).Scan(&state, &generation); err != nil {
			return intent, err
		}
		if state != "retired" || generation != old.Epoch {
			return intent, ErrVPNStale
		}
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM vpn_write_attempts WHERE identity_id=$1 AND phase<>'terminal')`, old.ID).Scan(&open); err != nil {
			return intent, err
		}
		if open || !terminalDisabled(ctx, tx, old.ID, epoch) {
			return intent, ErrVPNTerminal
		}
	}
	return intent, nil
}
func replacementRetireID(command string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:credential-retired:"+command)).String()
}

// A staged replay is not a new mutation or a completion claim. Later queue
// generations may legitimately be pending; it must never recreate identities.
func stagedReplacement(ctx context.Context, tx *sql.Tx, owner, command string) (bool, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1 AND action='credential_reissue_staged'`, replacementID(command, "staged")).Scan(&raw)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var plan credentialReplacement
	if json.Unmarshal(raw, &plan) != nil || plan.OwnerID != owner || len(plan.New) != 2 {
		return false, ErrVPNStale
	}
	var epoch string
	var hold bool
	if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&epoch, &hold); err != nil || hold || epoch != plan.RestoreEpoch {
		return false, ErrVPNUnavailable
	}
	return true, nil
}
func (s *CredentialRevoke) planReplacement(ctx context.Context, owner, command string) (credentialReplacement, bool, error) {
	tx, _, _, now, err := s.q.periods.begin(ctx, owner)
	if err != nil {
		return credentialReplacement{}, false, err
	}
	defer tx.Rollback()
	if err = s.authorize(ctx, tx, owner, now); err != nil {
		return credentialReplacement{}, false, err
	}
	if staged, e := stagedReplacement(ctx, tx, owner, command); e != nil {
		return credentialReplacement{}, false, e
	} else if staged {
		return credentialReplacement{}, true, tx.Commit()
	}
	intent, err := s.reissueBarrier(ctx, tx, owner, command)
	if err != nil {
		return credentialReplacement{}, false, err
	}
	var raw []byte
	var plan credentialReplacement
	err = tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1 AND action='credential_reissue_planned'`, replacementID(command, "plan")).Scan(&raw)
	if err == nil {
		if json.Unmarshal(raw, &plan) != nil || plan.OwnerID != owner || plan.RestoreEpoch != intent.RestoreEpoch {
			return plan, false, ErrVPNStale
		}
	} else if err == sql.ErrNoRows {
		var current bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM remote_identities WHERE user_id=$1 AND state='current')`, owner).Scan(&current); err != nil {
			return plan, false, err
		}
		if current {
			return plan, false, ErrVPNStale
		}
		plan = credentialReplacement{OwnerID: owner, RestoreEpoch: intent.RestoreEpoch, Old: intent.Identities, New: []CredentialProvisionScope{}}
		for _, mode := range []string{"ordinary", "bypass"} {
			var epoch int64
			if err = tx.QueryRowContext(ctx, `SELECT COALESCE(max(epoch),0) FROM remote_identities WHERE user_id=$1 AND mode=$2`, owner, mode).Scan(&epoch); err != nil {
				return plan, false, err
			}
			if epoch == int64(^uint64(0)>>1) {
				return plan, false, ErrVPNStale
			}
			plan.New = append(plan.New, CredentialProvisionScope{CommandID: command, OwnerID: owner, RestoreEpoch: intent.RestoreEpoch, IdentityID: replacementID(command, mode+":"+intent.RestoreEpoch), Mode: mode, Epoch: epoch + 1})
		}
		raw, _ = json.Marshal(plan)
		if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'old_terminal_before_provision','credential_reissue_planned',$3,$4)`, replacementID(command, "plan"), actor.FromContext(ctx).ID, string(raw), now); err != nil {
			return plan, false, err
		}
	} else {
		return plan, false, err
	}
	var published bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE id=$1 AND action='credential_reissue_staged')`, replacementID(command, "staged")).Scan(&published); err != nil {
		return plan, false, err
	}
	return plan, published, tx.Commit()
}

// Reissue stages BOTH new identities atomically only after old native writes are
// terminal and quota settled. All remote I/O is outside SQL transactions. Nil
// return means pending native apply, NOT physical revoke/access completion.
func (s *CredentialRevoke) Reissue(ctx context.Context, owner, command string) error {
	if !validCatalogID(owner) || !validCatalogID(command) {
		return ErrVPNStale
	}
	if s.provisioner == nil {
		return ErrVPNUnavailable
	}
	if err := s.provisioner.Ready(ctx); err != nil {
		return err
	}
	plan, published, err := s.planReplacement(ctx, owner, command)
	if err != nil || published {
		return err
	}
	observed := make([]CredentialProvisioned, len(plan.New))
	for i, scope := range plan.New {
		if err := ctx.Err(); err != nil {
			return err
		}
		call, stop := context.WithTimeout(ctx, 10*time.Second)
		result, err := s.provisioner.EnsureDisabled(call, scope)
		stop()
		if err != nil {
			return ErrVPNUnknown
		}
		if result.RemoteRef == "" || len(result.RemoteRef) > 256 || strings.ContainsAny(result.RemoteRef, "\r\n\t ") || strings.Contains(result.RemoteRef, "://") || !safeEvidenceRef.MatchString(result.Reference) {
			return ErrVPNStale
		}
		if err = s.provisioner.VerifyDisabled(scope, result); err != nil {
			return err
		}
		observed[i] = result
	}
	tx, state, _, now, err := s.q.periods.begin(ctx, owner)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.authorize(ctx, tx, owner, now); err != nil {
		return err
	}
	if staged, e := stagedReplacement(ctx, tx, owner, command); e != nil {
		return e
	} else if staged {
		return tx.Commit()
	}
	if _, err = s.reissueBarrier(ctx, tx, owner, command); err != nil {
		return err
	}
	var staged bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE id=$1 AND action='credential_reissue_staged')`, replacementID(command, "staged")).Scan(&staged); err != nil {
		return err
	}
	if staged {
		return tx.Commit()
	}
	for i, scope := range plan.New {
		var latest int64
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(max(epoch),0) FROM remote_identities WHERE user_id=$1 AND mode=$2`, owner, scope.Mode).Scan(&latest); err != nil {
			return err
		}
		if latest >= scope.Epoch {
			return ErrVPNStale
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,$3,$4,$5,'current')`, scope.IdentityID, owner, scope.Mode, scope.Epoch, observed[i].RemoteRef); err != nil {
			return err
		}
	}
	raw, _ := json.Marshal(plan)
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'disabled_replacements_pending_apply','credential_reissue_staged',$3,$4)`, replacementID(command, "staged"), actor.FromContext(ctx).ID, string(raw), now); err != nil {
		return err
	}
	if _, err = s.q.periods.refresh(ctx, tx, owner, state, now); err != nil {
		return err
	}
	return tx.Commit()
}

// Attach the settled old counter to the exact staged replacement. Authorization,
// plan/restore binding and existing counter proof run in the SAME owner TX.
// This does not open a quota generation; fresh native baseline/open authority
// remains mandatory in QuotaStore.OpenGeneration.
var errCredentialCounterBound = errors.New("credential_counter_already_bound")

// ResolveReissueCounter reads the server's staged replacement and the retired
// quota identity before asking the stock provider for either counter. The
// command's evidence reference is for audit; it cannot select a remote user.
func (s *CredentialRevoke) ResolveReissueCounter(ctx context.Context, owner, command, _ string) (QuotaObservation, error) {
	if !validCatalogID(owner) || !validCatalogID(command) || s.q.periods.quota == nil {
		return QuotaObservation{}, ErrCounterProof
	}
	source, ok := s.q.periods.quota.counter.(*StockQuotaSource)
	if !ok || source == nil {
		return QuotaObservation{}, ErrCounterProof
	}
	old, replacement, err := s.stockReissueTargets(ctx, owner, command)
	if err != nil {
		return QuotaObservation{}, err
	}
	call, cancel := context.WithTimeout(ctx, 2*QuotaPollTarget)
	defer cancel()
	return source.ReadReissue(call, old, replacement)
}

func (s *CredentialRevoke) stockReissueTargets(ctx context.Context, owner, command string) (old, replacement QuotaReadTarget, err error) {
	tx, _, _, now, err := s.q.periods.begin(ctx, owner)
	if err != nil {
		return old, replacement, err
	}
	defer tx.Rollback()
	if err = s.authorize(ctx, tx, owner, now); err != nil {
		return old, replacement, err
	}
	staged, err := stagedReplacement(ctx, tx, owner, command)
	if err != nil {
		return old, replacement, err
	}
	if !staged {
		return old, replacement, ErrVPNStale
	}
	var raw []byte
	if err = tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1`, replacementID(command, "staged")).Scan(&raw); err != nil {
		return old, replacement, err
	}
	var plan credentialReplacement
	if json.Unmarshal(raw, &plan) != nil || plan.OwnerID != owner {
		return old, replacement, ErrVPNStale
	}
	var next CredentialProvisionScope
	for _, scope := range plan.New {
		if scope.Mode == "bypass" && scope.OwnerID == owner && scope.RestoreEpoch == plan.RestoreEpoch {
			next = scope
			break
		}
	}
	if !validCatalogID(next.IdentityID) {
		return old, replacement, ErrVPNStale
	}
	c, err := readCounter(ctx, tx, owner)
	if err != nil {
		return old, replacement, err
	}
	old.Scope = QuotaCounterScope{OwnerID: owner, RestoreEpoch: plan.RestoreEpoch, IdentityEpoch: c.IdentityEpoch, Generation: c.Generation}
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT r.id,r.remote_ref,r.state FROM bypass_accounts a JOIN remote_identities r
		ON r.id=a.remote_identity AND r.user_id=a.user_id WHERE a.user_id=$1 AND r.mode='bypass' AND r.epoch=$2`,
		owner, c.IdentityEpoch).Scan(&old.Scope.IdentityID, &old.RemoteRef, &state); err != nil {
		return old, replacement, err
	}
	if old.Scope.IdentityID == next.IdentityID && old.Scope.IdentityEpoch == next.Epoch && state == "current" {
		return old, replacement, errCredentialCounterBound
	}
	if !c.Closed || state != "retired" {
		return old, replacement, ErrQuotaBarrier
	}
	for _, prior := range plan.Old {
		if prior.ID == old.Scope.IdentityID && prior.Epoch == old.Scope.IdentityEpoch {
			replacement.Scope = QuotaCounterScope{OwnerID: owner, RestoreEpoch: plan.RestoreEpoch, IdentityID: next.IdentityID, IdentityEpoch: next.Epoch, Generation: c.Generation}
			if err = tx.QueryRowContext(ctx, `SELECT remote_ref FROM remote_identities WHERE id=$1 AND user_id=$2 AND epoch=$3 AND mode='bypass' AND state='current'`,
				next.IdentityID, owner, next.Epoch).Scan(&replacement.RemoteRef); err != nil {
				return old, replacement, err
			}
			return old, replacement, tx.Commit()
		}
	}
	return old, replacement, ErrVPNStale
}

func (s *CredentialRevoke) RebindCounter(ctx context.Context, owner, command string, v QuotaObservation) error {
	if owner != v.OwnerID || !validCatalogID(command) || s.q.periods.quota == nil {
		return ErrCounterProof
	}
	_, err := s.q.periods.quota.reissueCounter(ctx, v, func(ctx context.Context, tx *sql.Tx, owner string, now time.Time) error {
		if err := s.authorize(ctx, tx, owner, now); err != nil {
			return err
		}
		staged, err := stagedReplacement(ctx, tx, owner, command)
		if err != nil {
			return err
		}
		if !staged {
			return ErrVPNStale
		}
		var raw []byte
		if err = tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1`, replacementID(command, "staged")).Scan(&raw); err != nil {
			return err
		}
		var plan credentialReplacement
		if json.Unmarshal(raw, &plan) != nil {
			return ErrVPNStale
		}
		for _, scope := range plan.New {
			if scope.Mode == "bypass" && scope.IdentityID == v.ReplacementID && scope.RestoreEpoch == v.RestoreEpoch && scope.OwnerID == owner {
				var current string
				var epoch int64
				if err := tx.QueryRowContext(ctx, `SELECT COALESCE(remote_identity::text,''),counter_epoch FROM bypass_accounts WHERE user_id=$1`, owner).Scan(&current, &epoch); err != nil {
					return err
				}
				if current == scope.IdentityID && epoch == scope.Epoch {
					return errCredentialCounterBound
				}
				return nil
			}
		}
		return ErrVPNStale
	})
	if errors.Is(err, errCredentialCounterBound) {
		return nil
	}
	return err
}
