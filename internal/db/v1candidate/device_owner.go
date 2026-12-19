package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Authentication/session ownership is server-bound, separate from HWID claims.
type DeviceOwnerAuthority interface {
	VerifyDeviceOwner(context.Context, string, int64) error
}
type DeviceModeStatus struct{ IdentityID, Mode, State string }
type OwnerDevice struct {
	RegisteredSlot
	State         string
	RetentionRank int64
	RegisteredAt  time.Time
	RegisteredVia []string
}
type OwnerDevices struct {
	Terms            EntitlementTerms `json:"-"`
	NextLimit        int64            `json:"-"`
	RegistryRevision int64
	RegistryHash     string
	Devices          []OwnerDevice
	Projections      []DeviceModeStatus
}
type DeviceUnbindCommand struct {
	ID, OwnerID, DeviceID string
	ExpectedRevision      int64
}

func (s *DeviceAdmissionStore) ownerAllowed(ctx context.Context, owner string, revision int64) bool {
	a, ok := s.authority.(DeviceOwnerAuthority)
	return ok && a.VerifyDeviceOwner(ctx, owner, revision) == nil
}
func (s *DeviceAdmissionStore) recordAdmission(ctx context.Context, tx *sql.Tx, r DeviceAdmissionRequest, device string) error {
	raw, _ := json.Marshal(map[string]any{"owner_id": r.OwnerID, "device_id": device, "identity_id": r.IdentityID, "identity_epoch": r.IdentityEpoch, "restore_epoch": r.RestoreEpoch})
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:device-origin:"+device+":"+r.IdentityID+":"+r.RestoreEpoch+":"+r.Reference)).String()
	_, err := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'device_admission','authenticated_registry_path','device_registered_via',$2) ON CONFLICT(id) DO NOTHING`, id, string(raw))
	return err
}
func (s *DeviceAdmissionStore) List(ctx context.Context, owner string) (OwnerDevices, error) {
	out := OwnerDevices{Devices: []OwnerDevice{}, Projections: []DeviceModeStatus{}}
	tx, state, revision, now, err := s.a.begin(ctx, owner)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if !s.ownerAllowed(ctx, owner, revision) {
		return out, ErrDeviceAdmission
	}
	out.Terms, err = s.a.refresh(ctx, tx, owner, state, now)
	if err != nil {
		return out, err
	}
	if out.Terms.NextTransition != nil {
		periods, e := loadPeriods(ctx, tx, owner)
		if e != nil {
			return out, e
		}
		ledger, e := allocationLedger(ctx, tx, owner, now, periods)
		if e != nil {
			return out, e
		}
		out.NextLimit = ledger.CapAt(*out.Terms.NextTransition)
	}
	registry, err := deviceRegistry(ctx, tx, owner)
	if err != nil {
		return out, err
	}
	out.RegistryHash = registry.Hash
	out.RegistryRevision = registry.Revision
	for _, e := range registry.Entries {
		d := OwnerDevice{RegisteredSlot: RegisteredSlot{ID: e.ID, Slot: int(e.Slot), Revision: e.Revision, SourcePeriod: e.SourcePeriod}, State: e.State, RetentionRank: e.Rank, RegisteredAt: e.RegisteredAt, RegisteredVia: []string{}}
		// These are authenticated registration-path facts, NOT a claim that a native
		// panel currently reports this HWID. Never include credentials or raw HWIDs.
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT r.mode FROM admin_audit a JOIN remote_identities r ON r.id::text=a.safe_diff->>'identity_id' AND r.user_id=$1 WHERE a.action='device_registered_via' AND a.safe_diff->>'owner_id'=$3 AND a.safe_diff->>'device_id'=$2 ORDER BY r.mode`, owner, e.ID, owner)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var mode string
			if err = rows.Scan(&mode); err != nil {
				rows.Close()
				return out, err
			}
			d.RegisteredVia = append(d.RegisteredVia, mode)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
		out.Devices = append(out.Devices, d)
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.mode,r.epoch,p.desired_generation,p.applied_generation,p.phase,p.desired,p.applied_proof FROM remote_identities r LEFT JOIN vpn_projection p ON p.identity_id=r.id WHERE r.user_id=$1 ORDER BY r.id`, owner)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v DeviceModeStatus
		var epoch int64
		var gen, applied sql.NullInt64
		var phase sql.NullString
		var desired, proof []byte
		if err = rows.Scan(&v.IdentityID, &v.Mode, &epoch, &gen, &applied, &phase, &desired, &proof); err != nil {
			rows.Close()
			return out, err
		}
		v.State = "pending"
		var d VPNDesired
		var c VPNCompletion
		if gen.Valid && applied.Valid && gen.Int64 == applied.Int64 && phase.String == "terminal" && json.Unmarshal(desired, &d) == nil && json.Unmarshal(proof, &c) == nil && d.IdentityEpoch == epoch && d.RegistryHash == registry.Hash && d.RegistryRevision == registry.Revision && c.ReadbackKnown && sameNative(d.Native, c.Observed) && sameDeviceRegistry(d, c) {
			v.State = "applied"
		}
		if phase.String == "unknown" || phase.String == "inflight" {
			v.State = "pending_unresolved"
		}
		out.Projections = append(out.Projections, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}
func (s *DeviceAdmissionStore) Unbind(ctx context.Context, c DeviceUnbindCommand) (RegisteredSlot, error) {
	var out RegisteredSlot
	if !validCatalogID(c.ID) || !validCatalogID(c.OwnerID) || !validCatalogID(c.DeviceID) || c.ExpectedRevision <= 0 {
		return out, ErrDeviceRegistry
	}
	tx, state, revision, now, err := s.a.begin(ctx, c.OwnerID)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if !s.ownerAllowed(ctx, c.OwnerID, revision) {
		return out, ErrDeviceAdmission
	}
	var status string
	err = tx.QueryRowContext(ctx, `SELECT id,slot_no,revision,source_period,state FROM registered_devices WHERE id=$1 AND user_id=$2 FOR UPDATE`, c.DeviceID, c.OwnerID).Scan(&out.ID, &out.Slot, &out.Revision, &out.SourcePeriod, &status)
	if err != nil {
		return out, ErrDeviceRegistry
	}
	hash := decreaseHash(c)
	var old []byte
	err = tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1`, c.ID).Scan(&old)
	if err == nil {
		var receipt map[string]string
		if json.Unmarshal(old, &receipt) != nil || receipt["command_hash"] != hash {
			return out, ErrDeviceRegistry
		}
		return out, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if status == "revoked" {
		return out, tx.Commit()
	}
	if out.Revision != c.ExpectedRevision {
		return out, ErrDeviceRegistry
	}
	_, err = tx.ExecContext(ctx, `UPDATE registered_devices SET state='revoked',revision=revision+1 WHERE id=$1 AND user_id=$2`, c.DeviceID, c.OwnerID)
	if err != nil {
		return out, err
	}
	out.Revision++
	raw, _ := json.Marshal(map[string]string{"command_hash": hash, "owner_id": c.OwnerID, "device_id": c.DeviceID})
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'device_owner','authenticated_device_unbind','device_unbind',$2)`, c.ID, string(raw))
	if err != nil {
		return out, err
	}
	if _, err = s.a.refresh(ctx, tx, c.OwnerID, state, now); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *DeviceAdmissionStore) OwnsAllocator(a *PeriodAllocator) bool {
	return s != nil && s.a == a && a != nil && a.devices == s
}
