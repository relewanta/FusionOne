package v1candidate

import (
	"context"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
	"sync"
	"testing"
	"time"
)

// An admitted external request pauses before network transport, never in SQL.
type browserBlockedCreate struct {
	CheckoutTransport
	entered, release chan struct{}
	once             sync.Once
}

func (b *browserBlockedCreate) OwnsOrderReturns() bool {
	return b.CheckoutTransport.(interface{ OwnsOrderReturns() bool }).OwnsOrderReturns()
}
func (b *browserBlockedCreate) Create(ctx context.Context, c payment.ExactContext, observe func(string, string, time.Time) error) (recovery.Invoice, error) {
	b.once.Do(func() { close(b.entered) })
	select {
	case <-ctx.Done():
		return recovery.Invoice{}, ctx.Err()
	case <-b.release:
	}
	return b.CheckoutTransport.Create(ctx, c, observe)
}
func BlockBrowserCreate(t *testing.T, f *BrowserPaidKindFixture) (func(context.Context) error, func()) {
	t.Helper()
	b := &browserBlockedCreate{CheckoutTransport: f.Checkout.provider, entered: make(chan struct{}), release: make(chan struct{})}
	f.Checkout.provider = b
	quotes, e := f.Quotes.WithCheckout(f.Checkout)
	require.NoError(t, e)
	f.Quotes = quotes
	var once sync.Once
	return func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-b.entered:
			return nil
		}
	}, func() { once.Do(func() { close(b.release) }) }
}
