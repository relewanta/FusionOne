package v1candidate

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

// Reuses local contract fixtures; these capabilities/rates are synthetic only.
type BrowserPurchaseFixture struct {
	DB           *sql.DB
	Quotes       *PurchaseQuotes
	Reads        *OrderReads
	Owner, Offer string
	SetSales     func(string) error
	Creates      func() int32
}

func NewBrowserPurchaseFixture(t *testing.T) BrowserPurchaseFixture {
	t.Helper()
	db, checkout, journal, command, sim, _, now := checkoutFixture(t, false)
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, journal.drafts)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	quotes, err = quotes.WithCheckout(checkout)
	require.NoError(t, err)
	sales, owner, _ := fixtureSales(t, db, now)
	return BrowserPurchaseFixture{DB: db, Quotes: quotes, Reads: reads, Owner: command.OwnerID, Offer: id(2), Creates: func() int32 { return sim.creates.Load() }, SetSales: func(mode string) error {
		var revision int64
		if err := db.QueryRow(`SELECT revision FROM sales_policy WHERE scope='all'`).Scan(&revision); err != nil {
			return err
		}
		_, err := sales.Change(owner, SalesChange{ID: uuid.NewString(), Scope: "all", Mode: mode, Reason: "synthetic_browser_sales", ExpectedRevision: revision})
		return err
	}}
}
