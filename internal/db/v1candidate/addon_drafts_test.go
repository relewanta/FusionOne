package v1candidate

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/orderdraft"
)

func addonDraftFixture(t *testing.T) (*sql.DB, *DraftStore, *PeriodAllocator, DraftCommand, AddonDraftCommand, *time.Time) {
	t.Helper()
	db, d, c, now, a := periodFixture(t)
	paidPeriodSource(t, db, d, c, *now, 1801)
	p, err := a.AllocatePaid(context.Background(), c.ID, c.OwnerID)
	require.NoError(t, err)
	_, err = a.ConfirmActivation(context.Background(), boundary(p, *now))
	require.NoError(t, err)
	v, err := a.ReadTerms(context.Background(), c.OwnerID)
	require.NoError(t, err)
	current := v.Current
	command := AddonDraftCommand{ID: id(1830), OwnerID: c.OwnerID, PeriodID: p.ID, Channel: "web", Quantity: 1, ExpectedPeriodRevision: current.PeriodRevision, ExpectedAnchorVersion: current.AnchorVersion, ExpectedBaseLimit: v.Devices}
	return db, d, a, c, command, now
}
func TestAddonDraftSQLFrozenSavedRateEndAndRecoveryContext(t *testing.T) {
	db, d, _, c, addon, now := addonDraftFixture(t)
	ctx := context.Background()
	*now = now.Add(12 * time.Hour)
	exec(t, db, `UPDATE tariffs SET extra_seat_rate='{"rate_minor":999999,"basis_seconds":1,"psp_minimum_minor":1,"rounding_policy":"ceil"}',revision=2`)
	exec(t, db, `DELETE FROM tariffs`)
	q, err := d.CreateAddon(ctx, addon)
	require.NoError(t, err)
	s := q.Quote.Snapshot()
	require.Equal(t, "device_extension", s.Kind)
	require.EqualValues(t, 52, s.AmountMinor)
	require.EqualValues(t, 103, s.Terms.SeatRateMinor)
	require.EqualValues(t, 4, s.Addon.BaseLimit)
	require.EqualValues(t, 5, s.Devices)
	require.True(t, s.Addon.PeriodEnd.After(q.ValidUntil))
	prepared, err := d.PreparedForNewAttempt(ctx, addon.ID, c.OwnerID)
	require.NoError(t, err)
	saved := prepared.UnverifiedServerContext()
	require.Equal(t, s.Kind, saved.Kind)
	require.EqualValues(t, 1, saved.Quantity)
	require.EqualValues(t, 52, saved.AmountMinor)
	*now = s.Addon.PeriodEnd.Add(time.Hour)
	replay, err := d.CreateAddon(ctx, addon)
	require.NoError(t, err)
	require.Equal(t, q.Quote.Hash(), replay.Quote.Hash())
	_, err = d.PreparedForNewAttempt(ctx, addon.ID, c.OwnerID)
	require.ErrorIs(t, err, orderdraft.ErrExpired)
	changed := addon
	changed.Quantity = 2
	_, err = d.CreateAddon(ctx, changed)
	require.ErrorIs(t, err, orderdraft.ErrSelectionChanged)
	var grants int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM device_extensions`).Scan(&grants))
	require.Zero(t, grants)
}
func TestAddonDraftSQLConcurrentReplayScopeAndPreconditions(t *testing.T) {
	db, d, _, _, addon, _ := addonDraftFixture(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	hashes := make(chan string, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); q, err := d.CreateAddon(ctx, addon); errs <- err; hashes <- q.Quote.Hash() }()
	}
	wg.Wait()
	close(errs)
	close(hashes)
	for err := range errs {
		require.NoError(t, err)
	}
	var expected string
	for hash := range hashes {
		if expected == "" {
			expected = hash
		}
		require.Equal(t, expected, hash)
	}
	foreign := addon
	foreign.ID = id(1860)
	foreign.OwnerID = userB
	_, err := d.CreateAddon(ctx, foreign)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
	stale := addon
	stale.ID = id(1861)
	stale.ExpectedPeriodRevision++
	_, err = d.CreateAddon(ctx, stale)
	require.ErrorIs(t, err, orderdraft.ErrSelectionChanged)
	cap := addon
	cap.ID = id(1862)
	cap.Quantity = 7
	_, err = d.CreateAddon(ctx, cap)
	require.EqualError(t, err, "device_cap_exceeded")
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM orders WHERE kind='device_extension'`).Scan(&count))
	require.Equal(t, 1, count)
}
func TestAddonDraftSQLExactBoundaryAndBan(t *testing.T) {
	db, d, a, c, addon, now := addonDraftFixture(t)
	ctx := context.Background()
	view, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	*now = view.Current.Period.End.Add(-time.Second)
	q, err := d.CreateAddon(ctx, addon)
	require.Error(t, err, "sub-kopeck minimum is an explicit decision, never changed price")
	require.Empty(t, q.ID)
	*now = view.Current.Period.End
	addon.ID = id(1870)
	_, err = d.CreateAddon(ctx, addon)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
	// A ban cannot be cleared by asking for another quote.
	exec(t, db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=2 WHERE id=$1`, c.OwnerID)
	addon.ID = id(1871)
	_, err = d.CreateAddon(ctx, addon)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
}
