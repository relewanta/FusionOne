package v1candidate

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Local durable dispatch tests use SYNTHETIC verifiers only. They establish no
// Panel/Node terminal ACK, physical disconnect, or real authenticated HWID cap.
func registryDispatchFixture(t *testing.T, mode string) (queueFixture, *RestoreVPNDriver, string) {
	t.Helper()
	if mode == "ordinary" {
		f, d := dispatchFixture(t)
		return f, d, f.ordinary
	}
	quota := quotaNativeSetup(t)
	_, err := quota.s.OpenGeneration(t.Context(), quotaEvidence(quota, 1, 0, 0, 0, 0, "dispatch_registry_open"))
	require.NoError(t, err)
	skew := time.Second
	reader, err := NewRestoreSessionReader(quota.db, &skew)
	require.NoError(t, err)
	driver, err := NewRestoreVPNDriver(reader, quota.driver, func() time.Time { return *quota.now })
	require.NoError(t, err)
	quota.q.driver = driver
	f := queueFixture{a: quota.s.a, q: quota.q, driver: quota.driver, c: quota.ordinaryCommand, now: quota.now, ordinary: quota.ordinary, bypass: quota.bypass, epoch: quota.epoch}
	return f, driver, f.bypass
}
func seedDispatchDevice(t *testing.T, f queueFixture) string {
	t.Helper()
	terms, err := f.a.ReadTerms(t.Context(), f.c.OwnerID)
	require.NoError(t, err)
	require.NotNil(t, terms.Current)
	device := uuid.NewString()
	exec(t, f.a.db, `INSERT INTO registered_devices(id,user_id,hwid_hash,slot_no,source_period,retention_rank,revision,state,registered_at) VALUES($1,$2,$3,1,$4,0,1,'registered',$5)`, device, f.c.OwnerID, strings.Repeat("a", 64), terms.Current.ID, *f.now)
	return device
}
func seedDispatchRetire(t *testing.T, f queueFixture, identity, protection string) {
	t.Helper()
	exec(t, f.a.db, `INSERT INTO security_restrictions(operation_id,subject_kind,subject_id,revision,kind,payload_hash,restore_epoch,protection_state) VALUES($1,'remote_identity',$2,1,'vpn_retire',$3,$4,$5)`, uuid.NewString(), identity, strings.Repeat("b", 64), f.epoch, protection)
}
func seedDispatchRevoke(t *testing.T, f queueFixture, identity string) {
	t.Helper()
	raw, err := json.Marshal(revokeIntent{OwnerID: f.c.OwnerID, RestoreEpoch: f.epoch, Revision: 1, Identities: []revokeIdentity{{ID: identity, Epoch: 1}}})
	require.NoError(t, err)
	exec(t, f.a.db, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'fixture','fixture_revocation','credential_revoke_requested',$2,$3)`, uuid.NewString(), string(raw), *f.now)
}
func TestNativeRegistryFenceSQLEnableRejectsChangedSourcesInBothModes(t *testing.T) {
	for _, mode := range []string{"ordinary", "bypass"} {
		for _, change := range []string{"new_registration", "revoked_device", "changed_rank", "pending_retire", "confirmed_retire", "revoke_intent"} {
			t.Run(mode+"/"+change, func(t *testing.T) {
				f, d, identity := registryDispatchFixture(t, mode)
				device := ""
				if change == "revoked_device" || change == "changed_rank" {
					device = seedDispatchDevice(t, f)
				}
				scope, err := f.q.Claim(t.Context(), identity)
				require.NoError(t, err)
				require.True(t, scope.Desired.Native.Enabled)
				switch change {
				case "new_registration":
					// No allocator refresh: isolate the producer-to-dispatch interval.
					exec(t, f.a.db, `INSERT INTO registered_devices(id,user_id,hwid_hash,slot_no,source_period,retention_rank,revision,state,registered_at) VALUES($1,$2,$3,1,$4,0,1,'registered',$5)`, uuid.NewString(), f.c.OwnerID, strings.Repeat("c", 64), scope.Desired.PeriodID, *f.now)
				case "revoked_device":
					exec(t, f.a.db, `UPDATE registered_devices SET state='revoked',revision=revision+1 WHERE id=$1`, device)
				case "changed_rank":
					exec(t, f.a.db, `UPDATE registered_devices SET retention_rank=retention_rank+1,revision=revision+1 WHERE id=$1`, device)
				case "pending_retire":
					seedDispatchRetire(t, f, identity, "pending")
				case "confirmed_retire":
					seedDispatchRetire(t, f, identity, "confirmed")
				case "revoke_intent":
					seedDispatchRevoke(t, f, identity)
				}
				var generation int64
				require.NoError(t, f.a.db.QueryRow(`SELECT desired_generation FROM vpn_projection WHERE identity_id=$1`, identity).Scan(&generation))
				require.Equal(t, scope.Generation, generation)
				writes := f.driver.writes
				_, err = d.Write(t.Context(), scope)
				require.ErrorIs(t, err, ErrVPNStale)
				require.Equal(t, writes, f.driver.writes)
				var phase string
				require.NoError(t, f.a.db.QueryRow(`SELECT phase FROM vpn_write_attempts WHERE id=$1`, scope.AttemptID).Scan(&phase))
				require.Equal(t, "inflight", phase, "rejected send retains its un-dispatched state")
			})
		}
	}
}
func TestNativeRegistryFenceSQLUnrelatedRetirementDoesNotBlockCurrentIdentity(t *testing.T) {
	f, d := dispatchFixture(t)
	scope, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	seedDispatchRetire(t, f, f.bypass, "pending")
	seedDispatchRevoke(t, f, f.bypass)
	_, err = d.Write(t.Context(), scope)
	require.NoError(t, err)
	require.Equal(t, 1, f.driver.writes)
}
func TestNativeRegistryFenceSQLDisableAndResolutionRemainAvailable(t *testing.T) {
	for _, operation := range []string{"disable", "resolve"} {
		t.Run(operation, func(t *testing.T) {
			f, d := dispatchFixture(t)
			if operation == "disable" {
				exec(t, f.a.db, `UPDATE users SET access_state='disabled',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, f.c.OwnerID)
			}
			scope, err := f.q.Claim(t.Context(), f.ordinary)
			require.NoError(t, err)
			if operation == "resolve" {
				_, err = d.Write(t.Context(), scope)
				require.NoError(t, err)
				*f.now = f.now.Add(11 * time.Second)
				scope, err = f.q.Claim(t.Context(), f.ordinary)
				require.NoError(t, err)
				require.True(t, scope.resolution)
			} else {
				require.False(t, scope.Desired.Native.Enabled)
			}
			seedDispatchRetire(t, f, f.ordinary, "pending")
			seedDispatchRevoke(t, f, f.ordinary)
			exec(t, f.a.db, `INSERT INTO registered_devices(id,user_id,hwid_hash,slot_no,source_period,retention_rank,revision,state,registered_at) VALUES($1,$2,$3,1,$4,0,1,'registered',$5)`, uuid.NewString(), f.c.OwnerID, strings.Repeat("d", 64), scope.Desired.PeriodID, *f.now)
			if operation == "resolve" {
				writes := f.driver.writes
				_, err = d.Resolve(t.Context(), scope)
				require.NoError(t, err)
				require.Equal(t, writes, f.driver.writes)
				require.Equal(t, 1, f.driver.resolves)
			} else {
				_, err = d.Write(t.Context(), scope)
				require.NoError(t, err)
				require.Equal(t, 1, f.driver.writes)
			}
		})
	}
}

func TestNativeRegistryFenceSQLLateTerminalACKCannotApplyChangedRegistryOrRetirement(t *testing.T) {
	for _, mode := range []string{"ordinary", "bypass"} {
		for _, change := range []string{"registry", "retire"} {
			t.Run(mode+"/"+change, func(t *testing.T) {
				f, d, identity := registryDispatchFixture(t, mode)
				device := seedDispatchDevice(t, f)
				scope, err := f.q.Claim(t.Context(), identity)
				require.NoError(t, err)
				require.True(t, scope.Desired.Native.Enabled)
				receipt, err := d.Write(t.Context(), scope)
				require.NoError(t, err)
				if change == "registry" {
					exec(t, f.a.db, `UPDATE registered_devices SET state='revoked',revision=revision+1 WHERE id=$1`, device)
				} else {
					seedDispatchRetire(t, f, identity, "pending")
				}
				applied, err := f.q.Complete(t.Context(), scope, receipt)
				require.NoError(t, err)
				require.False(t, applied)
				var phase string
				require.NoError(t, f.a.db.QueryRow(`SELECT phase FROM vpn_write_attempts WHERE id=$1`, scope.AttemptID).Scan(&phase))
				require.Equal(t, "terminal", phase, "verified old operation is drained, never redispatched")
				var desired, ack int64
				var enabled bool
				require.NoError(t, f.a.db.QueryRow(`SELECT desired_generation,applied_generation,(desired->'native'->>'enabled')::boolean FROM vpn_projection WHERE identity_id=$1`, identity).Scan(&desired, &ack, &enabled))
				require.Greater(t, desired, ack)
				if change == "retire" {
					require.False(t, enabled)
				}
			})
		}
	}
}

func TestNativeRegistryFenceSQLPendingRetirementClosesSharedAccessAndAdmission(t *testing.T) {
	f, r, _ := accessFixture(t)
	drainQuotaFixture(t, &f)
	require.NoError(t, f.s.a.devices.CheckAccess(t.Context(), r))
	local := queueFixture{a: f.s.a, c: f.ordinaryCommand, now: f.now, epoch: f.epoch}
	seedDispatchRetire(t, local, f.ordinary, "pending")
	_, err := f.s.a.devices.Admit(t.Context(), r)
	require.ErrorIs(t, err, ErrDeviceAdmission, "retired identity cannot retry an existing registration")
	fresh := r
	fresh.HWIDHash = strings.Repeat("e", 64)
	_, err = f.s.a.devices.Admit(t.Context(), fresh)
	require.ErrorIs(t, err, ErrDeviceAdmission, "retired identity cannot consume a new common slot")
	for _, identity := range []string{f.ordinary, f.bypass} {
		request := r
		request.IdentityID = identity
		require.ErrorIs(t, f.s.a.devices.CheckAccess(t.Context(), request), ErrDeviceAdmission)
	}
	var enabled bool
	require.NoError(t, f.db.QueryRow(`SELECT (desired->'native'->>'enabled')::boolean FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&enabled))
	require.False(t, enabled)
}
