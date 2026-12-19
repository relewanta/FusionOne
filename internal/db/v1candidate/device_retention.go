package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/google/uuid"
)

type DeviceRetentionResult struct {
	Retained, Revoked []string
	Explicit          bool
}

// ReconcileDeviceLimit consumes CURRENT sourced rights, never a client cap.
// T094's durable boundary producer must call this operation; a library call is
// not proof of offline/native boundary enforcement or operational scheduling.
func (s *DeviceAdmissionStore) ReconcileDeviceLimit(ctx context.Context, owner string) (DeviceRetentionResult, error) {
	tx, state, _, now, err := s.a.begin(ctx, owner)
	if err != nil {
		return DeviceRetentionResult{}, err
	}
	defer tx.Rollback()
	v, err := s.a.refreshCore(ctx, tx, owner, state, now, false)
	if err != nil {
		return DeviceRetentionResult{}, err
	}
	out, decision := s.reconcileDeviceLimitTx(ctx, tx, owner, v, now)
	if decision != nil && !errors.Is(decision, ErrDeviceRegistry) && !errors.Is(decision, ErrDeviceAdmission) {
		return out, decision
	}
	if _, err = s.a.refreshCore(ctx, tx, owner, state, now, false); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, decision
}
func (s *DeviceAdmissionStore) reconcileDeviceLimitTx(ctx context.Context, tx *sql.Tx, owner string, v EntitlementTerms, now time.Time) (DeviceRetentionResult, error) {
	out := DeviceRetentionResult{Retained: []string{}, Revoked: []string{}}
	if v.Current == nil || v.Devices <= 0 {
		return out, nil
	}
	scope, err := deviceEnforcementScope(ctx, tx, owner, v)
	if err != nil {
		return out, err
	}
	if s.authority == nil || s.authority.VerifyDeviceEnforcement(ctx, scope) != nil {
		return out, ErrDeviceAdmission
	}
	active := []DeviceRegistryEntry{}
	slots := []RegisteredSlot{}
	for _, e := range scope.Registry.Entries {
		if e.State == "registered" {
			active = append(active, e)
			slots = append(slots, RegisteredSlot{ID: e.ID, Slot: int(e.Slot), Revision: e.Revision, SourcePeriod: e.SourcePeriod})
		}
	}
	// Match the existing selection contract's slot_no,id order exactly.
	sort.Slice(slots, func(i, j int) bool {
		if slots[i].Slot == slots[j].Slot {
			return slots[i].ID < slots[j].ID
		}
		return slots[i].Slot < slots[j].Slot
	})
	if int64(len(active)) <= v.Devices {
		for _, e := range active {
			out.Retained = append(out.Retained, e.ID)
		}
		return out, nil
	}
	resolveSelection := func(command string) (DeviceRetentionResult, error) {
		// Retain the disabled desired target even when manual resolution is needed.
		raw, _ := json.Marshal(map[string]string{"owner_id": owner, "selection_command": command, "registry_hash": scope.Registry.Hash})
		receipt := uuid.NewSHA1(uuid.NameSpaceOID, append([]byte("r1:stale-device-selection:"), raw...)).String()
		if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'device_boundary','saved_selection_stale','device_selection_resolution',$2,$3) ON CONFLICT(id) DO NOTHING`, receipt, string(raw), now); err != nil {
			return out, err
		}
		return out, ErrDeviceRegistry
	}
	keep := map[string]bool{}
	plan, _, err := readDecrease(tx.QueryRowContext(ctx, decreaseSelect, owner))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err == nil && !plan.AppliesAt.After(now) {
		var already bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE action='device_cap_applied' AND safe_diff->>'selection_command'=$1)`, plan.CommandID).Scan(&already); err != nil {
			return out, err
		}
		if !already {
			var sourceAnchor int64
			if err = tx.QueryRowContext(ctx, `SELECT anchor_version FROM access_periods WHERE id=$1 AND user_id=$2`, plan.SourcePeriod, owner).Scan(&sourceAnchor); err != nil {
				return out, err
			}
			if sourceAnchor != plan.SourceAnchor || plan.TargetLimit != v.Devices || (plan.TargetPeriod != "" && plan.TargetPeriod != v.Current.ID) || plan.RegistryHash != decreaseHash(slots) || int64(len(plan.KeepDevices)) != v.Devices {
				return resolveSelection(plan.CommandID)
			}
			available := map[string]bool{}
			for _, e := range active {
				available[e.ID] = true
			}
			for _, id := range plan.KeepDevices {
				if !available[id] || keep[id] {
					return resolveSelection(plan.CommandID)
				}
				keep[id] = true
			}
			out.Explicit = true
		}
	}
	if !out.Explicit {
		sort.Slice(active, func(i, j int) bool {
			if active[i].Rank == active[j].Rank {
				return active[i].ID < active[j].ID
			}
			return active[i].Rank < active[j].Rank
		})
		for _, e := range active[:int(v.Devices)] {
			keep[e.ID] = true
		}
	}
	for _, e := range active {
		if keep[e.ID] {
			out.Retained = append(out.Retained, e.ID)
			continue
		}
		if _, err = tx.ExecContext(ctx, `UPDATE registered_devices SET state='revoked',revision=revision+1 WHERE id=$1 AND user_id=$2`, e.ID, owner); err != nil {
			return out, err
		}
		out.Revoked = append(out.Revoked, e.ID)
	}
	sort.Strings(out.Retained)
	sort.Strings(out.Revoked)
	selection := ""
	if out.Explicit {
		selection = plan.CommandID
	}
	raw, _ := json.Marshal(map[string]any{"owner_id": owner, "period_id": v.Current.ID, "anchor_version": v.Current.AnchorVersion, "common_cap": v.Devices, "registry_hash": scope.Registry.Hash, "retained": out.Retained, "revoked": out.Revoked, "selection_command": selection, "explicit": out.Explicit})
	receipt := uuid.NewSHA1(uuid.NameSpaceOID, append([]byte("r1:device-cap:"), raw...)).String()
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'device_boundary','saved_device_retention','device_cap_applied',$2,$3)`, receipt, string(raw), now); err != nil {
		return out, err
	}
	return out, nil
}
