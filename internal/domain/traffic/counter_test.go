package traffic

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func sample(s CounterState, raw, period, limit int64, limited bool) CounterSample {
	return CounterSample{IdentityEpoch: s.IdentityEpoch, Generation: s.Generation, RawLifetime: raw, PeriodCounter: period, NativeLimit: limit, Limited: limited}
}
func TestCounterPurchasedRemainderExpiryRenewalAndOldOverrun(t *testing.T) {
	s, err := NewCounterState().Credit(10_000_000_000)
	require.NoError(t, err)
	s, err = s.OpenGeneration()
	require.NoError(t, err)
	s, err = s.Observe(sample(s, 3_000_000_000, 3_000_000_000, 10_000_000_000, false))
	require.NoError(t, err)
	remaining, err := s.Remaining()
	require.NoError(t, err)
	require.EqualValues(t, 7_000_000_000, remaining)
	_, enabled, err := s.NativeAbsoluteLimit(3_000_000_000, false)
	require.NoError(t, err)
	require.False(t, enabled)
	limit, enabled, err := s.NativeAbsoluteLimit(3_000_000_000, true)
	require.NoError(t, err)
	require.True(t, enabled)
	require.EqualValues(t, 10_000_000_000, limit)
	_, err = s.Credit(10_000_000_000)
	require.ErrorIs(t, err, ErrInvalidCounter, "top-up waits for the old generation barrier")
	s, err = s.CloseGeneration(sample(s, 12_000_000_000, 12_000_000_000, 10_000_000_000, false))
	require.NoError(t, err)
	require.EqualValues(t, 10_000_000_000, s.Billable)
	require.EqualValues(t, 2_000_000_000, s.Overrun)
	old := sample(s, 13_000_000_000, 13_000_000_000, 10_000_000_000, false)
	s, err = s.Credit(10_000_000_000)
	require.NoError(t, err)
	s, err = s.OpenGeneration()
	require.NoError(t, err)
	_, err = s.Observe(old)
	require.ErrorIs(t, err, ErrInvalidCounter)
	remaining, err = s.Remaining()
	require.NoError(t, err)
	require.EqualValues(t, 10_000_000_000, remaining, "old overrun does not consume new top-up")
}
func TestCounterLimitedTailReplayResetAndReissue(t *testing.T) {
	s, err := NewCounterState().Credit(10)
	require.NoError(t, err)
	s, err = s.OpenGeneration()
	require.NoError(t, err)
	v := sample(s, 8, 8, 10, true)
	s, err = s.Observe(v)
	require.NoError(t, err)
	require.EqualValues(t, 10, s.Billable)
	s, err = s.Observe(v)
	require.NoError(t, err)
	require.EqualValues(t, 10, s.Billable)
	_, err = s.CloseGeneration(v)
	require.ErrorIs(t, err, ErrInvalidCounter, "provisional tail must settle before a new paid grant")
	s, err = s.Observe(sample(s, 9, 8, 10, true))
	require.NoError(t, err)
	require.EqualValues(t, 10, s.Billable)
	require.Zero(t, s.Overrun, "LIMITED tail cannot be applied again when counters catch up at different rates")
	s, err = s.Observe(sample(s, 10, 10, 10, true))
	require.NoError(t, err)
	require.EqualValues(t, 10, s.Billable)
	require.Zero(t, s.Overrun)
	_, err = s.Observe(sample(s, 0, 0, 10, false))
	require.ErrorIs(t, err, ErrInvalidCounter)
	_, err = s.Reissue()
	require.ErrorIs(t, err, ErrInvalidCounter)
	s, err = s.CloseGeneration(sample(s, 10, 10, 10, true))
	require.NoError(t, err)
	oldEpoch := s.IdentityEpoch
	s, err = s.Reissue()
	require.NoError(t, err)
	require.EqualValues(t, 10, s.Offset)
	require.EqualValues(t, 10, s.Billable)
	require.Equal(t, oldEpoch+1, s.IdentityEpoch)
	s, err = s.Credit(7)
	require.NoError(t, err)
	s, err = s.OpenGeneration()
	require.NoError(t, err)
	old := sample(s, 1, 1, 7, false)
	old.IdentityEpoch = oldEpoch
	_, err = s.Observe(old)
	require.ErrorIs(t, err, ErrInvalidCounter)
	remaining, err := s.Remaining()
	require.NoError(t, err)
	require.EqualValues(t, 7, remaining)
}
func TestCounterRejectsNegativeOverflowAndUnprovenGeneration(t *testing.T) {
	s := NewCounterState()
	_, err := s.Credit(-1)
	require.ErrorIs(t, err, ErrInvalidCounter)
	s, err = s.Credit(math.MaxInt64)
	require.NoError(t, err)
	_, err = s.Credit(1)
	require.ErrorIs(t, err, ErrInvalidCounter)
	s, err = s.OpenGeneration()
	require.NoError(t, err)
	for _, v := range []CounterSample{sample(s, -1, 0, 1, false), sample(s, 0, -1, 1, false), sample(s, 0, 0, -1, false), sample(s, math.MaxInt64, 0, 1, true)} {
		_, err = s.Observe(v)
		require.ErrorIs(t, err, ErrInvalidCounter)
	}
	_, _, err = s.NativeAbsoluteLimit(math.MaxInt64, true)
	require.ErrorIs(t, err, ErrInvalidCounter)
}
