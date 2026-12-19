package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
)

type CredentialCase struct {
	CommandID      string `json:"command_id"`
	State          string `json:"state"`
	NativePending  bool   `json:"native_pending"`
	CounterPending bool   `json:"counter_pending"`
}

// Readable operator case for partial/restarted work; applied is the existing
// authenticated native projection state, not a physical-client acceptance PASS.
func (s *CredentialRevoke) Case(ctx context.Context, owner, command string) (CredentialCase, error) {
	out := CredentialCase{CommandID: command, State: "revoke_requested"}
	if !validCatalogID(owner) || !validCatalogID(command) {
		return out, ErrVPNStale
	}
	tx, state, _, now, err := s.q.periods.begin(ctx, owner)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = s.authorize(ctx, tx, owner, now); err != nil {
		return out, err
	}
	var raw []byte
	if err = tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1 AND action='credential_revoke_requested'`, command).Scan(&raw); err != nil {
		return out, err
	}
	var intent revokeIntent
	if json.Unmarshal(raw, &intent) != nil || intent.OwnerID != owner {
		return out, ErrVPNStale
	}
	var epoch string
	var hold bool
	if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&epoch, &hold); err != nil {
		return out, err
	}
	if hold || epoch != intent.RestoreEpoch {
		out.State = "recovery_required"
		return out, tx.Commit()
	}
	var retired bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE id=$1 AND action='credential_retired')`, replacementRetireID(command)).Scan(&retired); err != nil {
		return out, err
	}
	if retired {
		out.State = "retired"
	}
	var plan credentialReplacement
	err = tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1 AND action='credential_reissue_planned'`, replacementID(command, "plan")).Scan(&raw)
	if err == sql.ErrNoRows {
		return out, tx.Commit()
	}
	if err != nil {
		return out, err
	}
	if json.Unmarshal(raw, &plan) != nil || plan.OwnerID != owner || plan.RestoreEpoch != epoch || len(plan.New) != 2 {
		return out, ErrVPNStale
	}
	out.State = "provisioning"
	staged, err := stagedReplacement(ctx, tx, owner, command)
	if err != nil {
		return out, err
	}
	if !staged {
		return out, tx.Commit()
	}
	terms, err := s.q.periods.refresh(ctx, tx, owner, state, now)
	if err != nil {
		return out, err
	}
	out.State = "pending_apply"
	out.NativePending = true
	if _, e := nativeActivationBoundary(ctx, tx, owner, terms, "", s.q.policy.AcceptStockObservations); e == nil {
		out.NativePending = false
	} else if e != ErrActivationProof {
		return out, e
	}
	if s.q.periods.quota != nil {
		var remote string
		var closed bool
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(remote_identity::text,''),generation_closed FROM bypass_accounts WHERE user_id=$1`, owner).Scan(&remote, &closed); err != nil {
			return out, err
		}
		for _, scope := range plan.New {
			if scope.Mode == "bypass" {
				out.CounterPending = closed || remote != scope.IdentityID
			}
		}
	}
	if !out.NativePending && out.CounterPending {
		out.State = "pending_counter"
	}
	if !out.NativePending && !out.CounterPending {
		out.State = "applied"
	}
	if terms.AccountState != "enabled" || terms.Current == nil {
		out.State = "held"
	}
	return out, tx.Commit()
}
