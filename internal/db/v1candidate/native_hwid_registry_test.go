package v1candidate

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestNativeHWIDRegistrySQLRequiresDurableCurrentScope(t *testing.T) {
	f, driver, identity := registryDispatchFixture(t, "ordinary")
	device := seedDispatchDevice(t, f)
	scope, err := f.q.Claim(t.Context(), identity)
	require.NoError(t, err)
	_, err = ActiveNativeHWIDHashes(t.Context(), f.a.db, scope, *f.now)
	require.ErrorIs(t, err, ErrVPNStale)
	require.NoError(t, driver.authorizeDispatch(t.Context(), scope, false))
	hashes, err := ActiveNativeHWIDHashes(t.Context(), f.a.db, scope, *f.now)
	require.NoError(t, err)
	require.Equal(t, []string{strings.Repeat("a", 64)}, hashes)
	forged := scope
	forged.Desired.CommonDevices++
	_, err = ActiveNativeHWIDHashes(t.Context(), f.a.db, forged, *f.now)
	require.ErrorIs(t, err, ErrVPNStale)
	exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=true`)
	_, err = ActiveNativeHWIDHashes(t.Context(), f.a.db, scope, *f.now)
	require.ErrorIs(t, err, ErrVPNStale)
	exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=false`)
	exec(t, f.a.db, `UPDATE registered_devices SET state='revoked',revision=revision+1 WHERE id=$1`, device)
	_, err = ActiveNativeHWIDHashes(t.Context(), f.a.db, scope, *f.now)
	require.ErrorIs(t, err, ErrVPNStale)
}
