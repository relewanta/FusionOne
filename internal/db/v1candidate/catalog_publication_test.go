package v1candidate

import (
	"context"
	"database/sql"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"sync"
	"testing"
	"time"
)

type publicationFixtureAuthority struct{ safety PublicationSafety }

func (a *publicationFixtureAuthority) AuthorizePublication(ctx context.Context, tx *sql.Tx, p actor.Principal, now time.Time) (PublicationSafety, error) {
	if err := (&salesFixtureAuthority{}).AuthorizeSales(ctx, tx, p, now); err != nil {
		return PublicationSafety{}, err
	}
	return a.safety, nil
}
func publicationFixture(t *testing.T) (*sql.DB, *CatalogPublisher, *publicationFixtureAuthority, context.Context, *time.Time) {
	t.Helper()
	db, _, d, _, now := draftFixture(t)
	authority := &publicationFixtureAuthority{PublicationSafety{Currency: "RUB", Limits: d.policy.Limits, MinimumKnown: true, TrialKnown: true, MinimumMinor: 1, TrialDevices: 3}}
	publisher, err := NewCatalogPublisher(context.Background(), db, func() time.Time { return *now }, authority)
	require.NoError(t, err)
	return db, publisher, authority, salesOwner(*now), now
}
func TestPublicationDeviceBounds(t *testing.T) {
	limits := orderdraft.Limits{DeviceMaximumKnown: true, DeviceMaximum: 10}
	for _, bad := range []int64{0, 1, 2, 20} {
		_, err := PaidDeviceSelection(bad, limits)
		require.ErrorIs(t, err, ErrPaidDeviceSelection)
	}
	got, err := PaidDeviceSelection(4, limits)
	require.NoError(t, err)
	require.EqualValues(t, 4, got)
	limits.DeviceMaximumKnown = false
	_, err = PaidDeviceSelection(4, limits)
	require.ErrorIs(t, err, ErrPaidDeviceSelection)
}

func TestPublicationSQLZeroTrialBoundRequiresDisabledTrial(t *testing.T) {
	db, p, authority, owner, _ := publicationFixture(t)
	authority.safety.TrialDevices = 0
	command := CatalogPublicationCommand{ID: id(12030), OfferID: id(2), Reason: "disabled_trial", ExpectedRevision: 1}
	require.NoError(t, p.Publish(owner, command))
	exec(t, db, `INSERT INTO benefit_configuration(singleton,revision,legal_version,trial_enabled,trial_days,ordinary_policy) VALUES(true,1,'fixture',true,1,'{}')`)
	command.ID = id(12031)
	command.ExpectedRevision = 2
	require.ErrorIs(t, p.Publish(owner, command), ErrPaidPublication)
}
func TestPublicationSQLRejectZeroSeatAndFractionalDiscountBeforeExposure(t *testing.T) {
	db, p, _, owner, _ := publicationFixture(t)
	command := CatalogPublicationCommand{id(12000), id(2), "owner_publish", 1}
	exec(t, db, `UPDATE tariffs SET sale_state='paused',extra_seat_rate=jsonb_set(extra_seat_rate,'{rate_minor}','0') WHERE id=$1`, id(2))
	require.ErrorIs(t, p.Publish(owner, command), ErrPaidPublication)
	exec(t, db, `UPDATE tariffs SET base_price_minor=1,extra_seat_rate=jsonb_set(extra_seat_rate,'{rate_minor}','103') WHERE id=$1`, id(2))
	seedPromo(t, db, "BAD99", "discount", 99, 2, promoTerms{TariffIDs: []string{id(2)}})
	require.ErrorIs(t, p.Publish(owner, command), ErrPaidPublication)
	var state string
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT sale_state,revision FROM tariffs WHERE id=$1`, id(2)).Scan(&state, &revision))
	require.Equal(t, "paused", state)
	require.EqualValues(t, 1, revision)
	exec(t, db, `UPDATE tariffs SET base_price_minor=101 WHERE id=$1`, id(2))
	exec(t, db, `UPDATE promo_definitions SET reward=20 WHERE code='BAD99'`)
	require.NoError(t, p.Publish(owner, command))
	require.NoError(t, p.Publish(owner, command))
	command.Reason = "different_reason"
	require.ErrorIs(t, p.Publish(owner, command), ErrResolutionConflict)
}
func TestPublicationSQLDiscountAndTrialCapabilitiesCloseBeforePayment(t *testing.T) {
	db, p, auth, owner, _ := publicationFixture(t)
	exec(t, db, `UPDATE tariffs SET base_price_minor=1 WHERE id=$1`, id(2))
	command := DiscountPublicationCommand{ID: id(12010), Code: "LOW99", Reason: "owner_discount", Percent: 99, MaxUses: 5, TariffIDs: []string{id(2)}}
	require.ErrorIs(t, p.DefineDiscount(owner, command), ErrPaidPublication)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM promo_definitions`).Scan(&count))
	require.Zero(t, count)
	exec(t, db, `UPDATE tariffs SET base_price_minor=101 WHERE id=$1`, id(2))
	command.Percent = 20
	require.NoError(t, p.DefineDiscount(owner, command))
	require.NoError(t, p.DefineDiscount(owner, command))
	auth.safety.TrialDevices = 20
	require.ErrorIs(t, p.Publish(owner, CatalogPublicationCommand{id(12011), id(2), "owner_publish", 1}), ErrPaidPublication)
	auth.safety.TrialDevices = 3
	auth.safety.MinimumKnown = false
	require.ErrorIs(t, p.Publish(owner, CatalogPublicationCommand{id(12012), id(2), "owner_publish", 1}), ErrPaidPublication)
}
func TestPublicationSQLOwnerCASAndAuditRollback(t *testing.T) {
	db, p, _, owner, _ := publicationFixture(t)
	exec(t, db, `UPDATE tariffs SET sale_state='paused' WHERE id=$1`, id(2))
	moderator := actor.WithContext(owner, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "moderator", Role: "moderator"})
	command := CatalogPublicationCommand{id(12020), id(2), "owner_publish", 1}
	require.ErrorIs(t, p.Publish(moderator, command), actor.ErrForbidden)
	exec(t, db, `CREATE FUNCTION fail_publication() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='catalog_published' THEN RAISE EXCEPTION 'fixture fault'; END IF; RETURN NEW; END $$;CREATE TRIGGER fail_publication BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_publication()`)
	require.Error(t, p.Publish(owner, command))
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT revision FROM tariffs WHERE id=$1`, id(2)).Scan(&revision))
	require.EqualValues(t, 1, revision)
	exec(t, db, `DROP TRIGGER fail_publication ON admin_audit;DROP FUNCTION fail_publication()`)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(i int) { defer wg.Done(); c := command; c.ID = id(12021 + i); errs <- p.Publish(owner, c) }(i)
	}
	wg.Wait()
	close(errs)
	ok, conflict := 0, 0
	for err := range errs {
		if err == nil {
			ok++
		} else {
			require.ErrorIs(t, err, ErrSalesRevision)
			conflict++
		}
	}
	require.Equal(t, 1, ok)
	require.Equal(t, 1, conflict)
}

type blockedPromoPublicationFixture struct{ entered, release chan struct{} }

func (b *blockedPromoPublicationFixture) AuthorizePromo(ctx context.Context, tx *sql.Tx, p actor.Principal, owner string, rev int64, code string) error {
	if err := (promoFixtureAuthority{}).AuthorizePromo(ctx, tx, p, owner, rev, code); err != nil {
		return err
	}
	close(b.entered)
	select {
	case <-b.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func TestPublicationSQLRedemptionFenceIncludesGrantAfterDefinitionExpiry(t *testing.T) {
	db, d, _, _, c, now := promoFixture(t)
	seedPromo(t, db, "EDGE99", "discount", 99, 1, promoTerms{TariffIDs: []string{id(2)}})
	early := *now
	late := early.Add(2 * time.Second)
	exec(t, db, `UPDATE promo_definitions SET expires_at=$1 WHERE code='EDGE99'`, early.Add(time.Second))
	exec(t, db, `UPDATE tariffs SET sale_state='paused',base_price_minor=1 WHERE id=$1`, id(2))
	blocker := &blockedPromoPublicationFixture{make(chan struct{}), make(chan struct{})}
	defer func() {
		select {
		case <-blocker.release:
		default:
			close(blocker.release)
		}
	}()
	d.promos.authority = blocker
	authority := &publicationFixtureAuthority{PublicationSafety{Currency: "RUB", Limits: d.policy.Limits, MinimumKnown: true, TrialKnown: true, MinimumMinor: 1, TrialDevices: 3}}
	p, err := NewCatalogPublisher(context.Background(), db, func() time.Time { return late }, authority)
	require.NoError(t, err)
	grantResult := make(chan error, 1)
	go func() { _, e := d.promos.Redeem(promoOwner(c.OwnerID), c.OwnerID, "EDGE99"); grantResult <- e }()
	select {
	case <-blocker.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("redeem not entered")
	}
	publishResult := make(chan error, 1)
	go func() {
		publishResult <- p.Publish(salesOwner(late), CatalogPublicationCommand{id(12030), id(2), "owner_publish", 1})
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		check, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		err := db.QueryRowContext(check, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event='advisory')`).Scan(&waiting)
		return err == nil && waiting
	}, time.Second, 10*time.Millisecond)
	close(blocker.release)
	require.NoError(t, <-grantResult)
	require.ErrorIs(t, <-publishResult, ErrPaidPublication)
}
