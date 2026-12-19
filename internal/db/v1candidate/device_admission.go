package v1candidate

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
)

var ErrDeviceAdmission = errors.New("shared_device_enforcement_required")
var ErrDeviceCapacity = errors.New("common_device_capacity_exhausted")
var ErrDeviceRegistry = errors.New("stale_or_revoked_device_registry")

type DeviceRegistryEntry struct {
	ID, HWIDHash, SourcePeriod, State string
	Slot, Rank, Revision              int64
	RegisteredAt                      time.Time
}
type DeviceRegistrySnapshot struct {
	Revision int64
	Hash     string
	Entries  []DeviceRegistryEntry
}
type DeviceIdentityScope struct {
	ID, Mode, RemoteRef, State string
	Epoch                      int64
}
type DeviceEnforcementScope struct {
	OwnerID, RestoreEpoch, PeriodID, PolicyHash string
	AccountRevision, AnchorVersion, CommonCap   int64
	Expiry                                      time.Time
	Registry                                    DeviceRegistrySnapshot
	Identities                                  []DeviceIdentityScope
}
type DeviceAdmissionRequest struct {
	OwnerID, IdentityID, RestoreEpoch, HWIDHash, Reference string
	IdentityEpoch, ExpectedRegistryRevision                int64
}

// Startup-bound LOCAL verifiers, no RPC while holding account locks. Both
// subscription-issuance identities must share this registry, not N+N. The
// server binds owner/path and the accepted client HWID claim; physical identity
// or prevention of copied VLESS use is outside the owner's business model.
type DeviceAdmissionAuthority interface {
	VerifyDeviceEnforcement(context.Context, DeviceEnforcementScope) error
	VerifyDeviceRequest(context.Context, DeviceEnforcementScope, DeviceAdmissionRequest) error
}
type DeviceAdmissionStore struct {
	a         *PeriodAllocator
	authority DeviceAdmissionAuthority
}

func NewDeviceAdmissionStore(a *PeriodAllocator, authority DeviceAdmissionAuthority) (*DeviceAdmissionStore, error) {
	if a == nil || a.devices != nil {
		return nil, ErrDeviceAdmission
	}
	s := &DeviceAdmissionStore{a, authority}
	a.devices = s
	return s, nil
}
func deviceRegistry(ctx context.Context, tx *sql.Tx, owner string) (DeviceRegistrySnapshot, error) {
	v := DeviceRegistrySnapshot{Entries: []DeviceRegistryEntry{}}
	rows, err := tx.QueryContext(ctx, `SELECT id,hwid_hash,source_period,state,slot_no,retention_rank,revision,registered_at FROM registered_devices WHERE user_id=$1 ORDER BY id`, owner)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var e DeviceRegistryEntry
		if err = rows.Scan(&e.ID, &e.HWIDHash, &e.SourcePeriod, &e.State, &e.Slot, &e.Rank, &e.Revision, &e.RegisteredAt); err != nil {
			return v, err
		}
		e.RegisteredAt = e.RegisteredAt.UTC()
		if e.Revision <= 0 || v.Revision > math.MaxInt64-e.Revision {
			return v, ErrDeviceRegistry
		}
		v.Revision += e.Revision
		v.Entries = append(v.Entries, e)
	}
	if err = rows.Err(); err != nil {
		return v, err
	}
	v.Hash = decreaseHash(v.Entries)
	return v, nil
}
func deviceEnforcementScope(ctx context.Context, tx *sql.Tx, owner string, v EntitlementTerms) (DeviceEnforcementScope, error) {
	s := DeviceEnforcementScope{OwnerID: owner, AccountRevision: v.AccountRevision, CommonCap: v.Devices, Identities: []DeviceIdentityScope{}}
	// Journal restrictions can be present before the account row is reconciled.
	// Both pending and confirmed bans must fence admission and BOTH projections;
	// checking only access_state would allow an old enabled target to survive.
	var hold, banned bool
	if err := tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold,EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind='user' AND subject_id=$1 AND kind='ban') FROM security_recovery_state WHERE singleton`, owner).Scan(&s.RestoreEpoch, &hold, &banned); err != nil || hold || banned {
		return s, ErrDeviceAdmission
	}
	if v.AccountState != "enabled" || v.Current == nil || v.Expiry == nil || v.Devices <= 0 || v.Devices > math.MaxInt32 {
		return s, ErrDeviceAdmission
	}
	s.PeriodID = v.Current.ID
	s.PolicyHash = v.Current.PolicyHash
	s.AnchorVersion = v.Current.AnchorVersion
	s.Expiry = *v.Expiry
	var err error
	s.Registry, err = deviceRegistry(ctx, tx, owner)
	if err != nil {
		return s, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,mode,remote_ref,state,epoch FROM remote_identities WHERE user_id=$1 ORDER BY id`, owner)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	currentOrdinary := false
	for rows.Next() {
		var i DeviceIdentityScope
		if err = rows.Scan(&i.ID, &i.Mode, &i.RemoteRef, &i.State, &i.Epoch); err != nil {
			return s, err
		}
		s.Identities = append(s.Identities, i)
		if i.Mode == "ordinary" && i.State == "current" {
			currentOrdinary = true
		}
	}
	if err = rows.Err(); err != nil {
		return s, err
	}
	if !currentOrdinary {
		return s, ErrDeviceAdmission
	}
	return s, nil
}
func (s *DeviceAdmissionStore) Admit(ctx context.Context, r DeviceAdmissionRequest) (RegisteredSlot, error) {
	var out RegisteredSlot
	raw, err := hex.DecodeString(r.HWIDHash)
	if s.authority == nil || !validCatalogID(r.OwnerID) || !validCatalogID(r.IdentityID) || !validCatalogID(r.RestoreEpoch) || r.IdentityEpoch <= 0 || r.ExpectedRegistryRevision < 0 || err != nil || len(raw) != 32 || hex.EncodeToString(raw) != r.HWIDHash || !safeEvidenceRef.MatchString(r.Reference) {
		return out, ErrDeviceAdmission
	}
	tx, state, _, now, err := s.a.begin(ctx, r.OwnerID)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	v, err := s.a.refresh(ctx, tx, r.OwnerID, state, now)
	if err != nil {
		return out, err
	}
	scope, err := deviceEnforcementScope(ctx, tx, r.OwnerID, v)
	if err != nil {
		return out, err
	}
	if scope.RestoreEpoch != r.RestoreEpoch || v.Current.AppliedAnchorVersion != v.Current.AnchorVersion {
		return out, ErrDeviceAdmission
	}
	// A restrictive journal/audit intent may precede identity replay. It must
	// close both new registration and an idempotent registration retry for this ID.
	var retired bool
	if err = tx.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind='remote_identity' AND subject_id=$2 AND kind='vpn_retire')
 OR EXISTS(SELECT 1 FROM admin_audit WHERE action='credential_revoke_requested' AND safe_diff->>'owner_id'=$1
 AND (COALESCE(jsonb_typeof(safe_diff->'identities'),'')<>'array'
 OR safe_diff->'identities' @> jsonb_build_array(jsonb_build_object('id',$2::text))))`, r.OwnerID, r.IdentityID).Scan(&retired); err != nil {
		return out, err
	}
	if retired {
		return out, ErrDeviceAdmission
	}
	matched := false
	for _, i := range scope.Identities {
		if i.ID == r.IdentityID && i.Epoch == r.IdentityEpoch && i.State == "current" {
			matched = true
		}
	}
	safe, _, err := policySafety(ctx, tx, v.Current.Policy.Hash(), now)
	if err != nil {
		return out, err
	}
	if !matched || !safe || s.authority.VerifyDeviceEnforcement(ctx, scope) != nil || s.authority.VerifyDeviceRequest(ctx, scope, r) != nil {
		return out, ErrDeviceAdmission
	}
	used := map[int64]bool{}
	rank := int64(-1)
	for _, e := range scope.Registry.Entries {
		if e.HWIDHash == r.HWIDHash {
			if e.State != "registered" {
				return out, ErrDeviceRegistry
			}
			out = RegisteredSlot{ID: e.ID, Slot: int(e.Slot), Revision: e.Revision, SourcePeriod: e.SourcePeriod}
			if err = s.recordAdmission(ctx, tx, r, out.ID); err != nil {
				return out, err
			}
			return out, tx.Commit()
		}
		if e.State == "registered" {
			used[e.Slot] = true
		}
		if e.Rank > rank {
			rank = e.Rank
		}
	}
	if scope.Registry.Revision != r.ExpectedRegistryRevision {
		return out, ErrDeviceRegistry
	}
	if int64(len(used)) >= scope.CommonCap {
		return out, ErrDeviceCapacity
	}
	if rank == math.MaxInt64 {
		return out, ErrDeviceRegistry
	}
	slot := int64(1)
	for used[slot] {
		slot++
	}
	if slot > scope.CommonCap {
		return out, ErrDeviceCapacity
	}
	out = RegisteredSlot{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:device:"+r.OwnerID+":"+r.HWIDHash)).String(), Slot: int(slot), Revision: 1, SourcePeriod: scope.PeriodID}
	// Save the documented default ordering now, including same-time UUID ties.
	var newRank int64
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM registered_devices WHERE user_id=$1 AND (registered_at<$2 OR (registered_at=$2 AND id<$3))`, r.OwnerID, now, out.ID).Scan(&newRank)
	if err != nil {
		return out, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE registered_devices SET retention_rank=retention_rank+1,revision=revision+1 WHERE user_id=$1 AND (registered_at>$2 OR (registered_at=$2 AND id>$3))`, r.OwnerID, now, out.ID)
	if err != nil {
		return out, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO registered_devices(id,user_id,hwid_hash,slot_no,source_period,retention_rank,revision,state,registered_at) VALUES($1,$2,$3,$4,$5,$6,1,'registered',$7)`, out.ID, r.OwnerID, r.HWIDHash, out.Slot, out.SourcePeriod, newRank, now)
	if err != nil {
		return out, err
	}
	if err = s.recordAdmission(ctx, tx, r, out.ID); err != nil {
		return out, err
	}
	// A registry result is pending until BOTH projections attest the exact new
	// registry scope. This operation never returns a credential/subscription URL.
	if _, err = s.a.refresh(ctx, tx, r.OwnerID, state, now); err != nil {
		return out, err
	}
	return out, tx.Commit()
}
