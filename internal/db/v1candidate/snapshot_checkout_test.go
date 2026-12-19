package v1candidate

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSnapshotCheckoutSQLLocalReplayAndOneConcurrentCreate(t *testing.T) {
	db, old, j, c, sim, vault, _ := checkoutFixture(t, true)
	vault.fail = "prepared"
	checkout, err := NewSnapshotCheckout(j, old.provider)
	require.NoError(t, err)
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := checkout.Open(context.Background(), c); results <- e }()
	}
	wg.Wait()
	close(results)
	winners := 0
	for e := range results {
		if e == nil {
			winners++
		} else {
			require.ErrorIs(t, e, ErrAttemptResolution)
		}
	}
	require.Positive(t, winners)
	require.EqualValues(t, 1, sim.creates.Load())
	restarted, err := NewSnapshotCheckout(j, old.provider)
	require.NoError(t, err)
	v, err := restarted.Open(t.Context(), c)
	require.NoError(t, err)
	require.EqualValues(t, 204, v.AmountMinor)
	require.NotEmpty(t, v.PayURL)
	var money int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&money))
	require.Zero(t, money, "invoice creation is not a financial fact")
}

func TestSnapshotCheckoutSQLUnknownNeverRecreatesAfterTTL(t *testing.T) {
	_, old, j, c, sim, _, now := checkoutFixture(t, true)
	checkout, err := NewSnapshotCheckout(j, old.provider)
	require.NoError(t, err)
	sim.mode.Store("lost_response")
	_, err = checkout.Open(t.Context(), c)
	require.ErrorIs(t, err, ErrAttemptResolution)
	*now = now.Add(time.Hour)
	_, err = j.Abandon(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	restarted, err := NewSnapshotCheckout(j, old.provider)
	require.NoError(t, err)
	_, err = restarted.Open(t.Context(), c)
	require.ErrorIs(t, err, ErrAttemptResolution)
	c.ID = id(31)
	_, err = restarted.Open(t.Context(), c)
	require.ErrorIs(t, err, ErrActivePurchase)
	require.EqualValues(t, 1, sim.creates.Load())
}

func TestSnapshotCheckoutSQLObservedIDResolvesFromLocalJournal(t *testing.T) {
	_, old, j, c, sim, _, _ := checkoutFixture(t, true)
	checkout, err := NewSnapshotCheckout(j, old.provider)
	require.NoError(t, err)
	sim.mode.Store("lookup_failure")
	_, err = checkout.Open(t.Context(), c)
	require.ErrorIs(t, err, ErrAttemptResolution)
	a, err := j.Read(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, checkoutTx, a.ExternalTx)
	sim.mode.Store("success")
	restarted, err := NewSnapshotCheckout(j, old.provider)
	require.NoError(t, err)
	v, err := restarted.Resolve(t.Context(), c)
	require.NoError(t, err)
	require.NotEmpty(t, v.PayURL)
	require.EqualValues(t, 1, sim.creates.Load())
}
