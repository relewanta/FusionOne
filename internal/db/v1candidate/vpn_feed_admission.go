package v1candidate

import (
	"context"
	"errors"
)

// AdmitFeedHWID reserves at most ONE canonical slot, shared by both identities.
// Owner/hash come from the server's subscription-token/HWID boundary. All real
// admission authorities, recovery/retirement fences and paid terms still apply.
// A successful reservation is pending, NOT permission to issue credentials:
// FeedSnapshotForHWID must subsequently verify the exact current native state.
func (q *VPNQueue) AdmitFeedHWID(ctx context.Context, owner, hwidHash string) error {
	if q == nil || q.periods == nil || q.periods.devices == nil || !validFeedHWIDHash(hwidHash) {
		return ErrDeviceAdmission
	}
	for attempt := 0; attempt < 2; attempt++ {
		requests, err := q.feedAdmissionRequests(ctx, owner, hwidHash)
		if err != nil {
			return err
		}
		for _, request := range requests {
			_, err = q.periods.devices.Admit(ctx, request)
			if err != nil {
				break
			}
		}
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrDeviceRegistry) {
			return err
		}
		// Refresh a local registry CAS once. No network call/native write is
		// involved, and a retry of the same owner/HWID cannot mint another slot.
	}
	return ErrDeviceRegistry
}

func (q *VPNQueue) feedAdmissionRequests(ctx context.Context, owner, hwidHash string) ([]DeviceAdmissionRequest, error) {
	tx, state, _, now, err := q.periods.beginWithFence(ctx, owner, true)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	terms, err := q.periods.refresh(ctx, tx, owner, state, now)
	if err != nil {
		return nil, err
	}
	fail := func(cause error) ([]DeviceAdmissionRequest, error) {
		// Denied issuance must retain refreshed restrictive native targets,
		// exactly as the existing device access boundary does.
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return nil, cause
	}
	scope, err := deviceEnforcementScope(ctx, tx, owner, terms)
	if err != nil {
		return fail(err)
	}
	requests := make([]DeviceAdmissionRequest, 0, 2)
	for _, mode := range []string{"ordinary", "bypass"} {
		found := false
		for _, identity := range scope.Identities {
			if identity.State != "current" || identity.Mode != mode {
				continue
			}
			if found {
				return fail(ErrDeviceAdmission)
			}
			found = true
			requests = append(requests, DeviceAdmissionRequest{OwnerID: owner, IdentityID: identity.ID,
				IdentityEpoch: identity.Epoch, RestoreEpoch: scope.RestoreEpoch, HWIDHash: hwidHash,
				ExpectedRegistryRevision: scope.Registry.Revision, Reference: "r1_subscription_hwid"})
		}
		if !found {
			return fail(ErrDeviceAdmission)
		}
	}
	return requests, tx.Commit()
}
