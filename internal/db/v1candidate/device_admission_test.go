package v1candidate

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Synthetic all-path admission proof only; no real Panel/client attestation.
type deviceFixtureAuthority struct{}

func (deviceFixtureAuthority) VerifyDeviceEnforcement(_ context.Context, s DeviceEnforcementScope) error {
	if s.Registry.Hash == "" || s.RestoreEpoch == "" || s.CommonCap <= 0 || len(s.Identities) < 2 {
		return ErrDeviceAdmission
	}
	return nil
}
func (deviceFixtureAuthority) VerifyDeviceRequest(_ context.Context, _ DeviceEnforcementScope, r DeviceAdmissionRequest) error {
	if r.Reference != "fixture_authenticated_device" {
		return ErrDeviceAdmission
	}
	return nil
}
func (deviceFixtureAuthority) VerifyDeviceOwner(_ context.Context, owner string, revision int64) error {
	if !validCatalogID(owner) || revision <= 0 {
		return ErrDeviceAdmission
	}
	return nil
}
func currentDeviceRevision(t *testing.T, f queueFixture) int64 {
	t.Helper()
	var revision int64
	require.NoError(t, f.a.db.QueryRow(`SELECT COALESCE(SUM(revision),0) FROM registered_devices WHERE user_id=$1`, f.c.OwnerID).Scan(&revision))
	return revision
}
func deviceRequest(f queueFixture, n int, identity string, revision int64) DeviceAdmissionRequest {
	return DeviceAdmissionRequest{OwnerID: f.c.OwnerID, IdentityID: identity, IdentityEpoch: 1, RestoreEpoch: f.epoch, HWIDHash: fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("synthetic_device_%d", n)))), Reference: "fixture_authenticated_device", ExpectedRegistryRevision: revision}
}
func admissionFixture(t *testing.T) (queueFixture, *DeviceAdmissionStore) {
	t.Helper()
	f := newQueueFixture(t, true)
	ctx := context.Background()
	for _, identity := range []string{f.ordinary, f.bypass} {
		_, err := f.q.RunOnce(ctx, identity)
		require.NoError(t, err)
	}
	return f, f.a.devices
}

func TestDeviceAdmissionSQLThreeIncludedAcrossModesRestartAndRace(t *testing.T) {
	f := newQueueFixtureDevices(t, true, 3)
	ctx := t.Context()
	for _, identity := range []string{f.ordinary, f.bypass} {
		_, err := f.q.RunOnce(ctx, identity)
		require.NoError(t, err)
	}
	terms, err := f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 3, terms.Devices)
	for n, identity := range []string{f.ordinary, f.bypass} {
		_, err = f.a.devices.Admit(ctx, deviceRequest(f, n, identity, currentDeviceRevision(t, f)))
		require.NoError(t, err)
	}
	revision := currentDeviceRevision(t, f)
	results := make(chan error, 2)
	start := make(chan struct{})
	for n, identity := range []string{f.ordinary, f.bypass} {
		go func(n int, identity string) {
			<-start
			_, e := f.a.devices.Admit(ctx, deviceRequest(f, n+2, identity, revision))
			results <- e
		}(n, identity)
	}
	close(start)
	winners := 0
	for range 2 {
		e := <-results
		if e == nil {
			winners++
		} else {
			require.ErrorIs(t, e, ErrDeviceRegistry)
		}
	}
	require.Equal(t, 1, winners)
	// Reconstruct the store over persisted primary state: restarting cannot mint
	// a second set of three places for the bypass identity.
	a, err := NewPeriodAllocator(ctx, f.a.db, func() time.Time { return *f.now }, periodFixtureAuthority{}, nil)
	require.NoError(t, err)
	s, err := NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	for _, identity := range []string{f.ordinary, f.bypass} {
		_, err = s.Admit(ctx, deviceRequest(f, 99, identity, currentDeviceRevision(t, f)))
		require.ErrorIs(t, err, ErrDeviceCapacity)
	}
	one, err := s.Admit(ctx, deviceRequest(f, 0, f.ordinary, 0))
	require.NoError(t, err)
	same, err := s.Admit(ctx, deviceRequest(f, 0, f.bypass, 0))
	require.NoError(t, err)
	require.Equal(t, one, same)
	var registered int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1 AND state='registered'`, f.c.OwnerID).Scan(&registered))
	require.Equal(t, 3, registered)
}

func TestDeviceAdmissionSQLCommonCapConcurrentLastSlotAndReplay(t *testing.T) {
	f, s := admissionFixture(t)
	ctx := context.Background()
	v, err := f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	for i := 0; i < int(v.Devices)-1; i++ {
		_, err = s.Admit(ctx, deviceRequest(f, i, f.ordinary, currentDeviceRevision(t, f)))
		require.NoError(t, err)
	}
	beforeRevision := currentDeviceRevision(t, f)
	var wg sync.WaitGroup
	out := make(chan error, 2)
	start := make(chan struct{})
	for i, identity := range []string{f.ordinary, f.bypass} {
		wg.Add(1)
		go func(n int, identity string) {
			defer wg.Done()
			<-start
			_, e := s.Admit(ctx, deviceRequest(f, n+100, identity, beforeRevision))
			out <- e
		}(i, identity)
	}
	close(start)
	wg.Wait()
	close(out)
	success := 0
	for e := range out {
		if e == nil {
			success++
		} else {
			require.ErrorIs(t, e, ErrDeviceRegistry)
		}
	}
	require.Equal(t, 1, success)
	var count int64
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1 AND state='registered'`, f.c.OwnerID).Scan(&count))
	require.Equal(t, v.Devices, count)
	_, err = s.Admit(ctx, deviceRequest(f, 999, f.bypass, currentDeviceRevision(t, f)))
	require.ErrorIs(t, err, ErrDeviceCapacity, "second remote account has no independent free slots")
	ordinary, err := s.Admit(ctx, deviceRequest(f, 0, f.ordinary, 0))
	require.NoError(t, err)
	bypass, err := s.Admit(ctx, deviceRequest(f, 0, f.bypass, 0))
	require.NoError(t, err)
	require.Equal(t, ordinary, bypass, "one HWID in both modes uses one slot")
	var a, b []byte
	require.NoError(t, f.a.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&a))
	require.NoError(t, f.a.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, f.bypass).Scan(&b))
	da, err := decodeVPN(a)
	require.NoError(t, err)
	db, err := decodeVPN(b)
	require.NoError(t, err)
	require.Equal(t, da.RegistryHash, db.RegistryHash)
	require.Equal(t, da.RegistryRevision, db.RegistryRevision)
	require.Equal(t, currentDeviceRevision(t, f), da.RegistryRevision)
}
func TestDeviceAdmissionSQLUnknownProofOwnerRestoreRevocationAndABA(t *testing.T) {
	f, s := admissionFixture(t)
	ctx := context.Background()
	r := deviceRequest(f, 1, f.ordinary, 0)
	s.authority = nil
	_, err := s.Admit(ctx, r)
	require.ErrorIs(t, err, ErrDeviceAdmission)
	_, err = f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	var raw []byte
	require.NoError(t, f.a.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&raw))
	d, err := decodeVPN(raw)
	require.NoError(t, err)
	require.False(t, d.Native.Enabled)
	require.True(t, d.AdmissionBlocked)
	s.authority = deviceFixtureAuthority{}
	wrong := r
	wrong.RestoreEpoch = id(2900)
	_, err = s.Admit(ctx, wrong)
	require.ErrorIs(t, err, ErrDeviceAdmission)
	wrong = r
	wrong.IdentityID = id(2901)
	_, err = s.Admit(ctx, wrong)
	require.ErrorIs(t, err, ErrDeviceAdmission)
	wrong = r
	wrong.Reference = "untrusted_header"
	_, err = s.Admit(ctx, wrong)
	require.ErrorIs(t, err, ErrDeviceAdmission)
	dev, err := s.Admit(ctx, r)
	require.NoError(t, err)
	exec(t, f.a.db, `UPDATE registered_devices SET state='revoked',revision=revision+1 WHERE id=$1`, dev.ID)
	_, err = s.Admit(ctx, r)
	require.ErrorIs(t, err, ErrDeviceRegistry)
	reject(t, f.a.db, `DELETE FROM registered_devices WHERE id=$1`, dev.ID)
	reject(t, f.a.db, `UPDATE registered_devices SET state='registered',revision=1 WHERE id=$1`, dev.ID)
	reject(t, f.a.db, `UPDATE registered_devices SET hwid_hash='different',revision=revision+1 WHERE id=$1`, dev.ID)
	exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=TRUE`)
	_, err = s.Admit(ctx, deviceRequest(f, 2, f.bypass, 2))
	require.ErrorIs(t, err, ErrDeviceAdmission)
}
func TestDeviceAdmissionSQLRegistryMismatchCannotAcknowledgeAndFailureRollsBack(t *testing.T) {
	f, s := admissionFixture(t)
	ctx := context.Background()
	exec(t, f.a.db, `CREATE FUNCTION device_fixture_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic-device-failure'; END $$; CREATE TRIGGER device_fixture_fault BEFORE UPDATE ON vpn_projection FOR EACH ROW EXECUTE FUNCTION device_fixture_fault()`)
	_, err := s.Admit(ctx, deviceRequest(f, 1, f.ordinary, 0))
	require.Error(t, err)
	var count int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM registered_devices`).Scan(&count))
	require.Zero(t, count)
	exec(t, f.a.db, `DROP TRIGGER device_fixture_fault ON vpn_projection`)
	_, err = s.Admit(ctx, deviceRequest(f, 1, f.ordinary, 0))
	require.NoError(t, err)
	scope, err := f.q.Claim(ctx, f.ordinary)
	require.NoError(t, err)
	receipt := f.driver.receipt(scope)
	receipt.RegistryHash = "fixture_stale_registry"
	applied, err := f.q.Complete(ctx, scope, receipt)
	require.NoError(t, err)
	require.False(t, applied, "matching Native metadata is insufficient without shared registry proof")
}

func TestDeviceAdmissionSQLPaidSeatRaisesOneCommonCap(t *testing.T) {
	db, d, a, c, addon, now := addonDraftFixture(t)
	ctx := context.Background()
	s, err := NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	f := queueFixture{a: a, c: c, now: now, ordinary: id(2920), bypass: id(2921), epoch: id(2922)}
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(TRUE,$1,FALSE,$2,1)`, f.epoch, *now)
	exec(t, db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture:device:ordinary','current'),($3,$2,'bypass',1,'fixture:device:bypass','current')`, f.ordinary, c.OwnerID, f.bypass)
	for i := 0; i < 4; i++ {
		_, err = s.Admit(ctx, deviceRequest(f, i, f.ordinary, currentDeviceRevision(t, f)))
		require.NoError(t, err)
	}
	_, err = s.Admit(ctx, deviceRequest(f, 4, f.bypass, currentDeviceRevision(t, f)))
	require.ErrorIs(t, err, ErrDeviceCapacity)
	draft, err := d.CreateAddon(ctx, addon)
	require.NoError(t, err)
	recordAddonPaidFixture(t, db, draft, now.Add(time.Microsecond), 2930)
	*now = now.Add(time.Millisecond)
	_, err = a.ApplyAddon(ctx, draft.ID, c.OwnerID)
	require.NoError(t, err)
	// Existing synthetic whole-source activation authority; no actual remote cap proof.
	v, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	proof := boundary(*v.Current, *now)
	proof.Devices = v.Devices
	_, err = a.ConfirmActivation(ctx, proof)
	require.NoError(t, err)
	_, err = s.Admit(ctx, deviceRequest(f, 4, f.bypass, currentDeviceRevision(t, f)))
	require.NoError(t, err)
	_, err = s.Admit(ctx, deviceRequest(f, 5, f.ordinary, currentDeviceRevision(t, f)))
	require.ErrorIs(t, err, ErrDeviceCapacity)
	_, err = a.ApplyAddon(ctx, draft.ID, c.OwnerID)
	require.NoError(t, err)
	v, err = a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 5, v.Devices)
}
