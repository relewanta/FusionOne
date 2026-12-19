package v1candidate

import (
	"context"
	"database/sql"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"sync"
	"testing"
	"time"
)

type ownerSourceFixtureAuthority struct{ now *time.Time }

func (a ownerSourceFixtureAuthority) AuthorizeOwnerSource(ctx context.Context, tx *sql.Tx, p actor.Principal, _ OwnerSourceCommand, _ catalog.ServerPolicy) error {
	return (&salesFixtureAuthority{}).AuthorizeSales(ctx, tx, p, *a.now)
}
func ownerSourcesFixture(t *testing.T) (*sql.DB, *PeriodAllocator, *OwnerSources, PeriodTerms, PeriodTerms, OwnerSourceCommand, context.Context, *time.Time) {
	t.Helper()
	db, d, c, now, a := periodFixture(t)
	ctx := context.Background()
	c.Devices = 10
	paidPeriodSource(t, db, d, c, *now, 14001)
	current, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	_, err = a.ConfirmActivation(ctx, boundary(current, *now))
	require.NoError(t, err)
	c.ID = id(14010)
	paidPeriodSource(t, db, d, c, *now, 14011)
	next, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	store, err := NewOwnerSources(a, ownerSourceFixtureAuthority{now}, time.Minute)
	require.NoError(t, err)
	return db, a, store, current, next, OwnerSourceCommand{ID: id(14100), OwnerID: c.OwnerID, Reason: "owner_gift", Days: 3, ExpectedAccountRevision: 1}, salesOwner(*now), now
}
func TestOwnerSourcesSQLPaidTenQueuedTenBonusThreeConcurrentOnce(t *testing.T) {
	db, _, s, current, next, c, owner, _ := ownerSourcesFixture(t)
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := s.Grant(owner, c, current.Policy.Snapshot()); errs <- e }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	gift, err := s.Grant(owner, c, current.Policy.Snapshot())
	require.NoError(t, err)
	require.EqualValues(t, 3, gift.Period.Devices)
	require.True(t, gift.Period.Start.Equal(next.Period.End))
	require.Equal(t, 72*time.Hour, gift.Period.End.Sub(gift.Period.Start))
	var paid, operator int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM financial_events),(SELECT count(*) FROM access_periods WHERE source_kind='operator')`).Scan(&paid, &operator))
	require.Equal(t, 2, paid)
	require.Equal(t, 1, operator)
	changed := c
	changed.OwnerID = userB
	_, err = s.Grant(owner, changed, current.Policy.Snapshot())
	require.ErrorIs(t, err, ErrSourcePreview)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods WHERE user_id=$1`, userB).Scan(&operator))
	require.Zero(t, operator)
}
func TestOwnerSourcesSQLTargetPreviewShortenAndWholeCancelPreservePaid(t *testing.T) {
	db, a, s, current, next, c, owner, _ := ownerSourcesFixture(t)
	gift, err := s.Grant(owner, c, current.Policy.Snapshot())
	require.NoError(t, err)
	request := OwnerSourceCommand{ID: id(14110), OwnerID: c.OwnerID, PeriodID: gift.ID, Reason: "owner_correction", Days: -1, ExpectedAccountRevision: 1}
	preview, err := s.Preview(owner, request)
	require.NoError(t, err)
	require.True(t, preview.NewEnd().Equal(gift.Period.End.Add(-24*time.Hour)))
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := s.Apply(owner, preview); errs <- e }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entitlement_adjustments`).Scan(&n))
	require.Equal(t, 1, n)
	request.ID = id(14111)
	request.Days = -2
	cancel, err := s.Preview(owner, request)
	require.NoError(t, err)
	require.True(t, cancel.NewEnd().Equal(gift.Period.Start))
	_, err = s.Apply(owner, cancel)
	require.NoError(t, err)
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM access_periods WHERE id=$1`, gift.ID).Scan(&state))
	require.Equal(t, "cancelled", state)
	for _, paid := range []PeriodTerms{current, next} {
		var start, end time.Time
		require.NoError(t, db.QueryRow(`SELECT starts_at,ends_at FROM access_periods WHERE id=$1`, paid.ID).Scan(&start, &end))
		require.True(t, start.Equal(paid.Period.Start))
		require.True(t, end.Equal(paid.Period.End))
	}
	view, err := a.ReadTerms(context.Background(), c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 10, view.Devices)
	request.ID = id(14112)
	request.PeriodID = current.ID
	request.Days = -1
	_, err = s.Preview(owner, request)
	require.ErrorIs(t, err, ErrSourcePaid)
}
func TestOwnerSourcesSQLPreviewExpiryRoleAndBoundsNeverOverridePaidSeats(t *testing.T) {
	_, _, s, current, _, c, owner, now := ownerSourcesFixture(t)
	gift, err := s.Grant(owner, c, current.Policy.Snapshot())
	require.NoError(t, err)
	moderator := actor.WithContext(owner, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: actor.FromContext(owner).ID, Role: "moderator"})
	other := c
	other.ID = id(14120)
	_, err = s.Grant(moderator, other, current.Policy.Snapshot())
	require.ErrorIs(t, err, actor.ErrForbidden)
	request := OwnerSourceCommand{ID: id(14121), OwnerID: c.OwnerID, PeriodID: gift.ID, Reason: "owner_correction", Days: -4, ExpectedAccountRevision: 1}
	_, err = s.Preview(owner, request)
	require.Error(t, err)
	request.Days = -1
	preview, err := s.Preview(owner, request)
	require.NoError(t, err)
	_, err = s.Apply(moderator, preview)
	require.ErrorIs(t, err, actor.ErrForbidden)
	*now = now.Add(time.Minute)
	_, err = s.Apply(owner, preview)
	require.ErrorIs(t, err, ErrSourcePreview)
	capRequest := c
	capRequest.ID = id(14122)
	capRequest.Days = 0
	_, err = s.CheckDevices(owner, capRequest, 11)
	require.ErrorIs(t, err, ErrSourceDevices)
	_, err = s.CheckDevices(owner, capRequest, 3)
	require.ErrorIs(t, err, ErrSourceDevices)
	_, err = s.CheckDevices(owner, capRequest, 10)
	require.NoError(t, err)
}
func TestOwnerSourcesSQLAdjustmentAuditFailureRollsBackSourceAndGeneration(t *testing.T) {
	db, _, s, current, _, c, owner, _ := ownerSourcesFixture(t)
	gift, err := s.Grant(owner, c, current.Policy.Snapshot())
	require.NoError(t, err)
	request := OwnerSourceCommand{ID: id(14130), OwnerID: c.OwnerID, PeriodID: gift.ID, Reason: "owner_correction", Days: -1, ExpectedAccountRevision: 1}
	preview, err := s.Preview(owner, request)
	require.NoError(t, err)
	exec(t, db, `CREATE FUNCTION fail_owner_source() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='owner_source_shortened' THEN RAISE EXCEPTION 'fixture fault'; END IF; RETURN NEW; END $$;CREATE TRIGGER fail_owner_source BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_owner_source()`)
	_, err = s.Apply(owner, preview)
	require.Error(t, err)
	var end time.Time
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT ends_at,revision FROM access_periods WHERE id=$1`, gift.ID).Scan(&end, &revision))
	require.True(t, end.Equal(gift.Period.End))
	require.EqualValues(t, 1, revision)
	var adjustments int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entitlement_adjustments`).Scan(&adjustments))
	require.Zero(t, adjustments)
	exec(t, db, `DROP TRIGGER fail_owner_source ON admin_audit;DROP FUNCTION fail_owner_source()`)
	_, err = s.Apply(owner, preview)
	require.NoError(t, err)
}
