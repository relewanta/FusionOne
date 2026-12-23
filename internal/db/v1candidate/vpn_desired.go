package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// VPNNativeTarget is an absolute desired state, never an increment, traffic
// reset or source of commercial rights. Disabled sends no zero/unlimited cap.
type VPNNativeTarget struct {
	Enabled           bool       `json:"enabled"`
	Devices           *int64     `json:"devices,omitempty"`
	Expiry            *time.Time `json:"expiry,omitempty"`
	Squads            []string   `json:"squads,omitempty"`
	TrafficLimitBytes *int64     `json:"traffic_limit_bytes,omitempty,string"`
	TrafficStrategy   string     `json:"traffic_strategy,omitempty"`
}
type VPNDesired struct {
	Version           int             `json:"version"`
	OwnerID           string          `json:"owner_id"`
	Mode              string          `json:"mode"`
	RemoteRef         string          `json:"remote_ref"`
	IdentityEpoch     int64           `json:"identity_epoch"`
	QuotaGeneration   int64           `json:"quota_generation,omitempty,string"`
	RestoreEpoch      string          `json:"restore_epoch"`
	PolicyBlocked     bool            `json:"policy_blocked"`
	RecoveryHold      bool            `json:"recovery_hold"`
	AccountGeneration int64           `json:"account_generation"`
	AccountRevision   int64           `json:"account_revision"`
	PeriodID          string          `json:"period_id"`
	AnchorVersion     int64           `json:"anchor_version"`
	PolicyHash        string          `json:"policy_hash"`
	CommonDevices     int64           `json:"common_devices"`
	RegistryRevision  int64           `json:"registry_revision,string"`
	RegistryHash      string          `json:"registry_hash"`
	AdmissionBlocked  bool            `json:"admission_blocked"`
	Native            VPNNativeTarget `json:"native"`
}

// enqueueVPNDesired is the sole R1 producer, called from the SAME transaction
// as allocator/mutation+derived target. No legacy mutable expiry/device maxima.
func (a *PeriodAllocator) enqueueVPNDesired(ctx context.Context, tx *sql.Tx, owner string, v EntitlementTerms, now, originDue time.Time) error {
	var epoch string
	hold := true
	err := tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&epoch, &hold)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,mode,epoch,remote_ref,state FROM remote_identities WHERE user_id=$1 ORDER BY id`, owner)
	if err != nil {
		return err
	}
	type identity struct {
		id, mode, ref, state string
		epoch                int64
	}
	var identities []identity
	for rows.Next() {
		var i identity
		if err = rows.Scan(&i.id, &i.mode, &i.epoch, &i.ref, &i.state); err != nil {
			rows.Close()
			return err
		}
		identities = append(identities, i)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	registry, err := deviceRegistry(ctx, tx, owner)
	if err != nil {
		return err
	}
	// Immutable revocation intents permanently fence the addressed IDs, including
	// an old active write completing later. New IDs require separate provisioning.
	revoked := map[string]bool{}
	rows, err = tx.QueryContext(ctx, `SELECT safe_diff FROM admin_audit WHERE action='credential_revoke_requested' AND safe_diff->>'owner_id'=$1`, owner)
	if err != nil {
		return err
	}
	for rows.Next() {
		var raw []byte
		var intent revokeIntent
		if err = rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		if err = json.Unmarshal(raw, &intent); err != nil {
			rows.Close()
			return err
		}
		for _, i := range intent.Identities {
			revoked[i.ID] = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	// Restrictive journal facts can arrive before their account/identity replay.
	// Both pending and confirmed retirements permanently close the addressed ID;
	// a late terminal receipt must not acknowledge an old enabled projection.
	rows, err = tx.QueryContext(ctx, `SELECT b.subject_id FROM security_restrictions b JOIN remote_identities r ON r.id::text=b.subject_id WHERE b.subject_kind='remote_identity' AND b.kind='vpn_retire' AND r.user_id=$1`, owner)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		revoked[id] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	enforced := false
	if a.devices != nil && a.devices.authority != nil {
		scope, e := deviceEnforcementScope(ctx, tx, owner, v)
		if e != nil && e != ErrDeviceAdmission {
			return e
		}
		if e == nil && a.devices.authority.VerifyDeviceEnforcement(ctx, scope) == nil {
			count := int64(0)
			for _, entry := range registry.Entries {
				if entry.State == "registered" {
					count++
				}
			}
			enforced = count <= v.Devices
		}
	}
	for _, i := range identities {
		d := VPNDesired{Version: 1, OwnerID: owner, Mode: i.mode, RemoteRef: i.ref, IdentityEpoch: i.epoch, RestoreEpoch: epoch, RecoveryHold: hold, AccountGeneration: v.Generation, AccountRevision: v.AccountRevision, CommonDevices: v.Devices}
		d.RegistryRevision = registry.Revision
		d.RegistryHash = registry.Hash
		d.AdmissionBlocked = !enforced
		var safetyDue any
		if v.Current != nil {
			p := v.Current
			d.PeriodID = p.ID
			d.AnchorVersion = p.AnchorVersion
			d.PolicyHash = p.PolicyHash
			safe, until, err := policySafety(ctx, tx, p.Policy.Hash(), now)
			if err != nil {
				return err
			}
			d.PolicyBlocked = !safe
			if safe {
				safetyDue = until
			}
			// Without a server-bound counter authority/quota plan bypass stays closed.
			if i.state == "current" && i.mode == "ordinary" && v.AccountState == "enabled" && !hold && epoch != "" && v.Devices > 0 && v.ordinaryExpiry != nil && !d.PolicyBlocked {
				cap := v.Devices
				end := nativeExpiry(*v.ordinaryExpiry, a.millisecondStart)
				d.Native = VPNNativeTarget{Enabled: true, Devices: &cap, Expiry: &end, Squads: p.Policy.Snapshot().SquadUUIDs}
			}
		}
		if i.state == "current" && i.mode == "bypass" && a.quota != nil && !hold && epoch != "" && !d.PolicyBlocked {
			d.Native, d.QuotaGeneration, err = a.quota.nativePlan(ctx, tx, owner, i.id, v)
			if err != nil {
				return err
			}
		}
		if !enforced || revoked[i.id] {
			d.Native = VPNNativeTarget{}
		}
		raw, _ := json.Marshal(d)
		_, err = tx.ExecContext(ctx, `INSERT INTO vpn_projection(identity_id,desired_generation,applied_generation,desired,phase,next_attempt_at,oldest_due_at) VALUES($1,1,0,$2,'idle',$3,$4) ON CONFLICT(identity_id) DO UPDATE SET desired_generation=vpn_projection.desired_generation+1,desired=EXCLUDED.desired,next_attempt_at=EXCLUDED.next_attempt_at,oldest_due_at=CASE WHEN vpn_projection.applied_generation=vpn_projection.desired_generation THEN EXCLUDED.oldest_due_at ELSE LEAST(vpn_projection.oldest_due_at,EXCLUDED.oldest_due_at) END WHERE vpn_projection.desired IS DISTINCT FROM EXCLUDED.desired`, i.id, string(raw), now, originDue)
		if err != nil {
			return err
		}
		// Freshness renewal is scheduling metadata, not a native mutation.
		if _, err = tx.ExecContext(ctx, `UPDATE vpn_projection SET safety_due_at=$2 WHERE identity_id=$1 AND safety_due_at IS DISTINCT FROM $2`, i.id, safetyDue); err != nil {
			return err
		}
	}
	return nil
}

// Stock Panel persists milliseconds. Round down so the remote right never
// extends past the contractual expiry; the paid period itself is unchanged.
func nativeExpiry(expiry time.Time, millisecondPanel bool) time.Time {
	if millisecondPanel {
		return expiry.Truncate(time.Millisecond)
	}
	return expiry
}
