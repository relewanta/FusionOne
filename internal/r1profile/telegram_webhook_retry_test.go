package r1profile

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTelegramWebhookRegistrationRetriesTransientFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var attempts atomic.Int32
	retryTelegramWebhookRegistration(ctx, func() error {
		if attempts.Add(1) < 3 {
			return errors.New("temporary Telegram API failure")
		}
		return nil
	}, time.Millisecond, 4*time.Millisecond)
	require.EqualValues(t, 3, attempts.Load())
}

func TestTelegramWebhookRegistrationStopsRetryingOnShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	attempted := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		retryTelegramWebhookRegistration(ctx, func() error {
			attempted <- struct{}{}
			return errors.New("temporary Telegram API failure")
		}, time.Hour, time.Hour)
	}()
	<-attempted
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Telegram webhook retry loop ignored shutdown")
	}
}
