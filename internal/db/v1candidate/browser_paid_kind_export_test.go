package v1candidate

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/payment"
	"testing"
	"time"
)

type BrowserPaidKindFixture struct {
	BrowserPurchaseFixture
	Checkout  *Checkout
	Allocator *PeriodAllocator
	Devices   *DeviceAdmissionStore
	Provider  *payment.ExactPlatega
	Money     *MoneyStore
	Kind      string
	Callback  func() map[string]any
	Process   func() error
}

func NewBrowserPaidKindFixture(t *testing.T, kind string) BrowserPaidKindFixture {
	t.Helper()
	require.Contains(t, []string{"ordinary_period", "device_extension", "bypass_pack"}, kind)
	ctx := context.Background()
	db, checkout, journal, cmd, sim, _, now := checkoutFixture(t, false)
	a, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, periodFixtureAuthority{}, periodFixtureAuthority{})
	require.NoError(t, err)
	// An explicit pre-existing paid period is initial state, never new-payment proof.
	dc := DraftCommand{ID: cmd.OrderID, OwnerID: cmd.OwnerID, OfferID: id(2), Channel: "web", Devices: 4}
	draft, err := journal.drafts.Read(ctx, dc.ID, dc.OwnerID)
	require.NoError(t, err)
	dc.SelectedTermsHash = draft.Quote.Snapshot().TermsHash
	paidPeriodSource(t, db, journal.drafts, dc, *now, 45010)
	period, err := a.AllocatePaid(ctx, dc.ID, dc.OwnerID)
	require.NoError(t, err)
	_, err = a.ConfirmActivation(ctx, boundary(period, *now))
	require.NoError(t, err)
	product := period.ID
	if kind == "ordinary_period" {
		product = id(2)
	}
	if kind == "bypass_pack" {
		seedBypassPackage(t, db, 101)
		product = id(90)
	}
	devices, err := NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	exec(t, db, `INSERT INTO registered_devices(id,user_id,hwid_hash,slot_no,source_period,retention_rank,revision,state) VALUES($1,$2,'synthetic-browser-hwid',1,$3,1,1,'registered')`, id(45020), cmd.OwnerID, period.ID)
	quota, err := NewQuotaStore(ctx, a)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, journal.drafts)
	require.NoError(t, err)
	quotes, err := NewPurchaseQuotes(reads)
	require.NoError(t, err)
	quotes, err = quotes.WithCheckout(checkout)
	require.NoError(t, err)
	money, err := NewMoneyStore(journal)
	require.NoError(t, err)
	provider := checkout.provider.(*payment.ExactPlatega)
	sales, owner, _ := fixtureSales(t, db, now)
	setSales := func(mode string) error {
		var revision int64
		if e := db.QueryRow(`SELECT revision FROM sales_policy WHERE scope='all'`).Scan(&revision); e != nil {
			return e
		}
		_, e := sales.Change(owner, SalesChange{ID: uuid.NewString(), Scope: "all", Mode: mode, Reason: "synthetic_browser_sales", ExpectedRevision: revision})
		return e
	}
	f := BrowserPaidKindFixture{BrowserPurchaseFixture: BrowserPurchaseFixture{DB: db, Quotes: quotes, Reads: reads, Owner: cmd.OwnerID, Offer: product, SetSales: setSales, Creates: func() int32 { return sim.creates.Load() }}, Checkout: checkout, Allocator: a, Devices: devices, Provider: provider, Money: money, Kind: kind}
	f.Callback = func() map[string]any {
		sim.mu.Lock()
		defer sim.mu.Unlock()
		record := sim.invoices[checkoutTx]
		raw, e := json.Marshal(map[string]any{"id": checkoutTx, "status": "CONFIRMED", "amount": record.Amount, "currency": "RUB", "paymentMethod": 2, "payload": record.Payload})
		require.NoError(t, e)
		return map[string]any{"body": string(raw), "headers": map[string]string{"Content-Type": "application/json", "X-MerchantId": checkoutMerchant, "X-Secret": "synthetic-secret-only"}}
	}
	f.Process = func() error {
		sim.mode.Store("confirmed")
		var inbox string
		if e := db.QueryRow(`SELECT id FROM payment_inbox WHERE origin='webhook' ORDER BY received_at LIMIT 1`).Scan(&inbox); e != nil {
			return e
		}
		result, e := money.ProcessInbox(ctx, inbox, provider, func(context.Context, payment.ExactStatus) (ServerPaidTime, error) {
			return ServerPaidTime{Provider: "platega", Merchant: checkoutMerchant, Transaction: checkoutTx, Reference: "synthetic_browser_authoritative_time", PaidAt: *now, Known: true}, nil
		})
		if e != nil {
			return e
		}
		if kind == "ordinary_period" {
			_, e = a.AllocatePaid(ctx, result.OrderID, cmd.OwnerID)
		} else if kind == "device_extension" {
			_, e = a.ApplyAddon(ctx, result.OrderID, cmd.OwnerID)
		} else {
			_, e = quota.GrantPaid(ctx, result.OrderID, cmd.OwnerID)
		}
		return e
	}
	return f
}
