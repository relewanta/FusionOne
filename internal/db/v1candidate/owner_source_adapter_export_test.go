package v1candidate

import (
	"context"
	"database/sql"
	"remnawave-fusion/internal/domain/catalog"
	"testing"
	"time"
)

// Reuse the existing paid10/queuedpaid10 fixture in external HTTP composition
// tests without importing the HTTP package into the candidate package itself.
func OwnerSourceAdapterFixture(t *testing.T) (*sql.DB, *OwnerSources, OwnerSourceCommand, catalog.ServerPolicy, context.Context, *time.Time) {
	db, _, store, current, _, command, ctx, now := ownerSourcesFixture(t)
	return db, store, command, current.Policy.Snapshot(), ctx, now
}

func SourceProfileAdapterFixture(t *testing.T) (*sql.DB, *PeriodAllocator, *DraftStore, *TransitionProcessor, *VPNQueue, DraftCommand, *time.Time, context.Context, BenefitRuntimeAuthority, OwnerSourceAuthority, PromoAuthority) {
	db, d, c, now, _ := periodFixture(t)
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return *now }, periodFixtureAuthority{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	transitions, err := NewTransitionProcessor(a)
	if err != nil {
		t.Fatal(err)
	}
	transitions.clock = func(context.Context, *sql.Tx) (time.Time, error) { return *now, nil }
	q, err := NewVPNQueue(context.Background(), a, VPNQueuePolicy{Lease: time.Minute, RetryDelay: time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return db, a, d, transitions, q, c, now, salesOwner(*now), &benefitRuntimeFixtureAuthority{}, ownerSourceFixtureAuthority{now}, promoFixtureAuthority{}
}

func SourceProfileLegalFixture(t *testing.T, db *sql.DB, now *time.Time) (*LegalArchive, LegalPublication) {
	t.Helper()
	archive, err := NewLegalArchive(context.Background(), db, func() time.Time { return *now }, &legalFixtureAuthority{})
	if err != nil {
		t.Fatal(err)
	}
	published, err := archive.Publish(salesOwner(*now), LegalPublishCommand{id(19500), "fixture_publication", 0}, legalFixtureBundle())
	if err != nil {
		t.Fatal(err)
	}
	return archive, published
}

func OrderReadAdapterFixture(t *testing.T) (*sql.DB, *OrderReads, string, string) {
	db, d, c, _, a := periodFixture(t)
	draft, err := d.CreateOrdinary(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	reads, err := NewOrderReads(a, d)
	if err != nil {
		t.Fatal(err)
	}
	return db, reads, c.OwnerID, draft.ID
}

func LifecycleAdapterFixture(t *testing.T) (*sql.DB, *VPNQueue, string, string, *time.Time) {
	f := newQueueFixture(t, true)
	return f.a.db, f.q, f.c.OwnerID, f.ordinary, f.now
}
func LifecycleFixtureResolve(t *testing.T, q *VPNQueue, now *time.Time, identity string) (bool, int, int) {
	t.Helper()
	driver := &queueFixtureDriver{now: now}
	q.driver = driver
	applied, err := q.RunOnce(context.Background(), identity)
	if err != nil {
		t.Fatal(err)
	}
	return applied, driver.resolves, driver.writes
}
func LifecycleChildQueue(t *testing.T, db *sql.DB, at time.Time, driver VPNDriver) (*VPNQueue, *TransitionProcessor) {
	t.Helper()
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return at }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewTransitionProcessor(a)
	if err != nil {
		t.Fatal(err)
	}
	p.clock = func(context.Context, *sql.Tx) (time.Time, error) { return at, nil }
	q, err := NewVPNQueue(context.Background(), a, VPNQueuePolicy{Lease: time.Second, RetryDelay: time.Second}, driver)
	if err != nil {
		t.Fatal(err)
	}
	return q, p
}

func PurchaseQuoteAdapterFixture(t *testing.T) (*sql.DB, *PurchaseQuotes, string, string, int64) {
	db, d, c, _, a := periodFixture(t)
	reads, err := NewOrderReads(a, d)
	if err != nil {
		t.Fatal(err)
	}
	quotes, err := NewPurchaseQuotes(reads)
	if err != nil {
		t.Fatal(err)
	}
	var revision int64
	if err = db.QueryRow(`SELECT revision FROM users WHERE id=$1`, c.OwnerID).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	return db, quotes, c.OwnerID, c.OfferID, revision
}

func PurchaseActionAdapterFixture(t *testing.T) (*sql.DB, *PurchaseQuotes, string, string, string, func() int32) {
	db, checkout, journal, c, sim, _, now := checkoutFixture(t, false)
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return *now }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	reads, err := NewOrderReads(a, journal.drafts)
	if err != nil {
		t.Fatal(err)
	}
	quotes, err := NewPurchaseQuotes(reads)
	if err != nil {
		t.Fatal(err)
	}
	quotes, err = quotes.WithCheckout(checkout)
	if err != nil {
		t.Fatal(err)
	}
	return db, quotes, c.OwnerID, c.OrderID, c.SnapshotHash, func() int32 { return sim.creates.Load() }
}

func OrderReturnAdapterFixture(t *testing.T) (*sql.DB, *PurchaseQuotes, *OrderReads, string, string, string, func() (int32, string, string)) {
	db, checkout, journal, c, sim, _, now := checkoutFixture(t, false)
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return *now }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	reads, err := NewOrderReads(a, journal.drafts)
	if err != nil {
		t.Fatal(err)
	}
	quotes, err := NewPurchaseQuotes(reads)
	if err != nil {
		t.Fatal(err)
	}
	quotes, err = quotes.WithCheckout(checkout)
	if err != nil {
		t.Fatal(err)
	}
	return db, quotes, reads, c.OwnerID, c.OrderID, c.SnapshotHash, func() (int32, string, string) {
		sim.mu.Lock()
		defer sim.mu.Unlock()
		return sim.creates.Load(), sim.returnURL, sim.failedURL
	}
}
