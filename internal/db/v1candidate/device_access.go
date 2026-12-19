package v1candidate

import (
	"context"
	"encoding/hex"
)

// CheckAccess is a shared LOCAL decision for an already registered device on
// either native path. It never enrolls a device, issues a credential, or asserts
// that a Panel/Node actually consults this decision. Such path bindings and the
// authenticated HWID/enforcement authority are required separately. A consumer
// must recheck on use; success is not a reusable bearer or a cached access lease.
func (s *DeviceAdmissionStore) CheckAccess(ctx context.Context, r DeviceAdmissionRequest) error {
	if s == nil || s.a == nil || s.authority == nil {
		return ErrDeviceAdmission
	}
	hwid, err := hex.DecodeString(r.HWIDHash)
	if !validCatalogID(r.OwnerID) || !validCatalogID(r.IdentityID) || !validCatalogID(r.RestoreEpoch) || r.IdentityEpoch <= 0 || r.ExpectedRegistryRevision < 0 || err != nil || len(hwid) != 32 || hex.EncodeToString(hwid) != r.HWIDHash || !safeEvidenceRef.MatchString(r.Reference) {
		return ErrDeviceAdmission
	}
	q, ok := s.a.activation.(*VPNQueue)
	if !ok || q == nil || q.driver == nil || q.driver.Ready(ctx) != nil {
		return ErrDeviceAdmission
	}
	// Capability readiness above may perform I/O; all checks below are local and
	// share the current recovery fence and account transaction.
	tx, state, _, now, err := s.a.beginWithFence(ctx, r.OwnerID, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	fail := func(cause error) error {
		// Preserve refreshed expiry/ban/restore targets even when access is denied.
		if e := tx.Commit(); e != nil {
			return e
		}
		return cause
	}
	v, err := s.a.refresh(ctx, tx, r.OwnerID, state, now)
	if err != nil {
		return err
	}
	scope, err := deviceEnforcementScope(ctx, tx, r.OwnerID, v)
	if err != nil {
		return fail(err)
	}
	if scope.RestoreEpoch != r.RestoreEpoch || scope.Registry.Revision != r.ExpectedRegistryRevision || v.Current.AppliedAnchorVersion != v.Current.AnchorVersion {
		return fail(ErrDeviceRegistry)
	}
	var banned bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind='user' AND subject_id=$1 AND kind='ban')`, r.OwnerID).Scan(&banned); err != nil {
		return err
	}
	if banned {
		return fail(ErrDeviceAdmission)
	}
	matched := false
	for _, identity := range scope.Identities {
		if identity.ID == r.IdentityID && identity.Epoch == r.IdentityEpoch && identity.State == "current" {
			matched = true
		}
	}
	if !matched || s.authority.VerifyDeviceEnforcement(ctx, scope) != nil || s.authority.VerifyDeviceRequest(ctx, scope, r) != nil {
		return fail(ErrDeviceAdmission)
	}
	registered := false
	for _, entry := range scope.Registry.Entries {
		if entry.HWIDHash == r.HWIDHash && entry.State == "registered" && entry.Slot > 0 && entry.Slot <= scope.CommonCap {
			registered = true
		}
	}
	if !registered {
		return fail(ErrDeviceRegistry)
	}
	// Every current/retired identity must attest the exact registry and target.
	if _, err = nativeActivationBoundary(ctx, tx, r.OwnerID, v, "", q.policy.AcceptStockObservations); err != nil {
		return fail(ErrDeviceAdmission)
	}
	var enabled bool
	if err = tx.QueryRowContext(ctx, `SELECT desired->'native'->>'enabled'='true' FROM vpn_projection WHERE identity_id=$1`, r.IdentityID).Scan(&enabled); err != nil {
		return err
	}
	if !enabled {
		return fail(ErrDeviceAdmission)
	}
	return tx.Commit()
}
