package r1profile

import (
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/contracts/integration"
	"testing"
)

func TestLaunchMerchantBoundsManualReviewAndUnknownCapabilities(t *testing.T) {
	c := localCheckoutFixture("http://127.0.0.1:1").Capabilities
	c.MaximumMinor.Value = 100000001
	c.RegistryRecovery = false
	c.OffHostIndex = false
	narrowed := launchMerchantCapabilities(c)
	require.EqualValues(t, 100, narrowed.MinimumMinor.Value)
	require.EqualValues(t, 100000000, narrowed.MaximumMinor.Value)
	require.False(t, narrowed.RegistryRecovery, "owner policy is not an invented search capability")
	for _, n := range []int64{100, 100000000} {
		require.Equal(t, "payable_in_fixture", narrowed.CheckLocalQuote(n, "reference"))
	}
	require.Equal(t, "below_minimum_requires_decision", narrowed.CheckLocalQuote(99, "reference"))
	require.Equal(t, "amount_out_of_range", narrowed.CheckLocalQuote(100000001, "reference"))
	unknown := launchMerchantCapabilities(integration.MerchantCapabilities{})
	require.Equal(t, "capability_required", unknown.CheckLocalQuote(100, "reference"))
	c.MinimumMinor.Value = 200
	c.MaximumMinor.Value = 99999999
	narrowed = launchMerchantCapabilities(c)
	require.EqualValues(t, 200, narrowed.MinimumMinor.Value)
	require.EqualValues(t, 99999999, narrowed.MaximumMinor.Value)
}
