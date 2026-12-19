package v1candidate

import (
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestVPNNativeTargetComparison(t *testing.T) {
	cap := int64(4)
	end := time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC)
	a := VPNNativeTarget{Enabled: true, Devices: &cap, Expiry: &end, Squads: []string{"b", "a"}}
	b := a
	b.Squads = []string{"a", "b"}
	require.True(t, sameNative(a, b), "squad order is not a different policy")
	other := int64(5)
	b.Devices = &other
	require.False(t, sameNative(a, b))
	b = a
	b.Expiry = nil
	require.False(t, sameNative(a, b), "missing expiry must not mean unlimited access")
	b = a
	quota := int64(10_000_000_000)
	b.TrafficLimitBytes = &quota
	b.TrafficStrategy = "NO_RESET"
	require.False(t, sameNative(a, b), "unexpected ordinary quota cannot acknowledge unlimited access")
	require.False(t, sameNative(b, a), "comparison must reject missing quota in either direction")
	b = a
	b.TrafficStrategy = "MONTHLY"
	require.False(t, sameNative(a, b), "unexpected reset strategy cannot acknowledge ordinary access")
	a.TrafficStrategy = "NO_RESET"
	b = a
	require.False(t, sameNative(a, b), "quota-less reset policies are not canonical enabled targets")
	a.TrafficStrategy = ""
	b = a
	a.TrafficLimitBytes = &quota
	a.TrafficStrategy = "NO_RESET"
	require.False(t, sameNative(a, b), "missing quota readback cannot confirm bypass")
	b = a
	b.TrafficStrategy = "MONTHLY"
	require.False(t, sameNative(a, b), "reset strategy must match")
	b = a
	otherQuota := quota - 1
	b.TrafficLimitBytes = &otherQuota
	require.False(t, sameNative(a, b))
	b = a
	require.True(t, sameNative(a, b))
	a = VPNNativeTarget{}
	b.Enabled = false
	require.True(t, sameNative(a, b), "disabled target writes no cap/expiry/reset")
}
