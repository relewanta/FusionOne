package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/notifier"
)

type restoreOTPCapture struct {
	notifier.Notifier
	code  string
	calls int
}

func (n *restoreOTPCapture) SendOTP(_ context.Context, _ string, code string) error {
	n.code = code
	n.calls++
	return nil
}

type restoreOTPSourceFixture struct {
	mu              sync.Mutex
	policy          auth.RestoreSessionPolicy
	err             error
	reads, rotateAt int
}

func (s *restoreOTPSourceFixture) ReadSessionPolicy(context.Context) (auth.RestoreSessionPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	if s.rotateAt > 0 && s.reads == s.rotateAt {
		s.policy.Epoch = uuid.NewString()
	}
	return s.policy, s.err
}
func restoreOTPFixture(t *testing.T) (*RestoreOTP, *restoreOTPSourceFixture, *restoreOTPCapture, string) {
	t.Helper()
	sm := concurrencyRedis(t)
	capture := &restoreOTPCapture{}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	source := &restoreOTPSourceFixture{policy: auth.RestoreSessionPolicy{Epoch: uuid.NewString(), CompletedAt: now.Add(-time.Minute), ClockSkewKnown: true}}
	service, err := NewRestoreOTP(NewAuthService(nil, sm, capture, nil), source, func() time.Time { return now })
	require.NoError(t, err)
	email := "restore-" + uuid.NewString() + "@example.test"
	epoch := source.policy.Epoch
	t.Cleanup(func() {
		a, b := restoreOTPKeys(epoch, email)
		_ = sm.Client().Del(context.Background(), a, b, "otp:"+email, "otp_attempts:"+email).Err()
	})
	return service, source, capture, email
}
func TestRestoreOTPRedisEpochIsolationAndLegacyDenial(t *testing.T) {
	s, source, capture, email := restoreOTPFixture(t)
	ctx := t.Context()
	require.NoError(t, s.service.state.Client().Set(ctx, "otp:"+email, "111111", time.Minute).Err())
	_, err := s.Verify(ctx, email, "111111")
	require.ErrorIs(t, err, auth.ErrRestoreSession, "legacy restored key never authenticates current epoch")
	oldEpoch := uuid.NewString()
	oldKey, oldAttempts := restoreOTPKeys(oldEpoch, email)
	t.Cleanup(func() { _ = s.service.state.Client().Del(context.Background(), oldKey, oldAttempts).Err() })
	require.NoError(t, s.service.state.Client().Set(ctx, oldKey, "222222", time.Minute).Err())
	_, err = s.Verify(ctx, email, "222222")
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	require.NoError(t, s.Send(ctx, email))
	require.Regexp(t, `^\d{6}$`, capture.code)
	require.NoError(t, s.service.state.Client().Del(ctx, "otp:"+email).Err())
	ok, err := s.service.VerifyOTP(ctx, email, capture.code)
	require.False(t, ok)
	require.Error(t, err, "new epoch key cannot be consumed by legacy verifier")
	epoch, err := s.Verify(ctx, email, capture.code)
	require.NoError(t, err)
	require.Equal(t, source.policy.Epoch, epoch)
	epoch, err = s.Verify(ctx, email, capture.code)
	require.Empty(t, epoch)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
}
func TestRestoreOTPRedisConcurrentSingleUseAndBruteforce(t *testing.T) {
	s, _, capture, email := restoreOTPFixture(t)
	require.NoError(t, s.Send(t.Context(), email))
	correct := capture.code
	var success atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			epoch, err := s.Verify(context.Background(), email, correct)
			if err == nil && epoch != "" {
				success.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	require.EqualValues(t, 1, success.Load())
	require.NoError(t, s.Send(t.Context(), email))
	wrong := "000000"
	if capture.code == wrong {
		wrong = "999999"
	}
	start = make(chan struct{})
	success.Store(0)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			epoch, err := s.Verify(context.Background(), email, wrong)
			if err == nil || epoch != "" {
				success.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	require.Zero(t, success.Load())
	_, err := s.Verify(t.Context(), email, capture.code)
	require.ErrorIs(t, err, auth.ErrRestoreSession, "three wrong guesses invalidate the challenge")
}
func TestRestoreOTPRedisHeldUnknownAndEpochChangeDuringVerify(t *testing.T) {
	s, source, capture, email := restoreOTPFixture(t)
	source.policy.Hold = true
	require.ErrorIs(t, s.Send(t.Context(), email), auth.ErrRestoreSession)
	require.Zero(t, capture.calls)
	source.policy.Hold = false
	source.policy.ClockSkewKnown = false
	require.ErrorIs(t, s.Send(t.Context(), email), auth.ErrRestoreSession)
	source.policy.ClockSkewKnown = true
	source.err = errors.New("private_source_failure")
	require.ErrorIs(t, s.Send(t.Context(), email), auth.ErrRestoreSession)
	source.err = nil
	require.NoError(t, s.Send(t.Context(), email))
	source.rotateAt = source.reads + 2
	epoch, err := s.Verify(t.Context(), email, capture.code)
	require.Empty(t, epoch)
	require.ErrorIs(t, err, auth.ErrRestoreSession, "epoch change during verification cannot yield a bound proof")
}
