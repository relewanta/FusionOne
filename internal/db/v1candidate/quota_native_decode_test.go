package v1candidate

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
	"time"
)

func TestNativeCounterDecodeExactMandatoryFieldsWithoutProofPromotion(t *testing.T) {
	at := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	scope := QuotaCounterScope{userA, id(2301), id(2300), 1, 1}
	identity := RemnawaveCounterIdentity{ID: 17, Username: "fixture-bypass"}
	raw := `{"response":{"id":17,"username":"fixture-bypass","status":"LIMITED","trafficLimitStrategy":"NO_RESET","trafficLimitBytes":9007199254741000,"userTraffic":{"usedTrafficBytes":9007199254740993,"lifetimeUsedTrafficBytes":9007199254740993}}}`
	sample, err := DecodeActiveRemnawaveCounter([]byte(raw), identity, scope, "fixture_counter_payload", at)
	require.NoError(t, err)
	require.EqualValues(t, 9007199254740993, sample.Sample.RawLifetime)
	require.EqualValues(t, 9007199254740993, sample.Sample.PeriodCounter)
	require.True(t, sample.Sample.Limited)
	require.Equal(t, scope, sample.QuotaCounterScope)
	for _, bad := range []string{`{}`, strings.Replace(raw, `"id":17`, `"id":18`, 1), strings.Replace(raw, `"NO_RESET"`, `"MONTH"`, 1), strings.Replace(raw, `"lifetimeUsedTrafficBytes":9007199254740993`, `"unknown":0`, 1), strings.Replace(raw, `"usedTrafficBytes":9007199254740993`, `"usedTrafficBytes":1.5`, 1), strings.ReplaceAll(raw, `9007199254740993`, `9223372036854775808`)} {
		_, err := DecodeActiveRemnawaveCounter([]byte(bad), identity, scope, "fixture_counter_payload", at)
		require.ErrorIs(t, err, ErrCounterProof)
	}
}
