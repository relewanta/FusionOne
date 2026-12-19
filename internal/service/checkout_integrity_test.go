package service

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"sync"
	"sync/atomic"
	"testing"
)

type intentProvider struct {
	calls atomic.Int32
	fail  bool
}

func (p *intentProvider) ID() string                         { return "intent-test" }
func (p *intentProvider) ValidateWebhook(*http.Request) bool { return false }
func (p *intentProvider) CheckPayment(context.Context, string) (payment.Status, float64, error) {
	return payment.StatusPending, 0, nil
}
func (p *intentProvider) CreateInvoice(ctx context.Context, req payment.InvoiceRequest) (payment.InvoiceResponse, error) {
	p.calls.Add(1)
	if req.OrderID == "" {
		return payment.InvoiceResponse{}, errors.New("missing durable order id")
	}
	if p.fail {
		return payment.InvoiceResponse{}, errors.New("simulated unknown timeout")
	}
	return payment.InvoiceResponse{TransactionID: uuid.NewString(), PayURL: "https://provider.example.test/pay"}, nil
}
func TestConcurrentCheckoutUsesOneProviderInvoice(t *testing.T) {
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,devices_count) VALUES($1,3)`, id)
	require.NoError(t, err)
	tariff := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	provider := &intentProvider{}
	manager := payment.NewManager()
	manager.Register(provider)
	manager.SetDefault(provider.ID())
	svc := NewBillingService(repo, nil, NewPricingService(repo))
	var wg sync.WaitGroup
	invoices := make(chan string, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			invoice, err := svc.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", tariff, 3)
			errs <- err
			if invoice != nil {
				invoices <- invoice.TransactionID
			}
		}()
	}
	wg.Wait()
	close(errs)
	close(invoices)
	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, int32(1), provider.calls.Load())
	first := ""
	for tx := range invoices {
		if first == "" {
			first = tx
		}
		require.Equal(t, first, tx)
	}
	var payments, intents int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payments WHERE user_id=$1`, id).Scan(&payments))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM checkout_attempts WHERE user_id=$1`, id).Scan(&intents))
	require.Equal(t, 1, payments)
	require.Equal(t, 1, intents)
}
func TestUnknownProviderOutcomeNeverCreatesBlindSecondInvoice(t *testing.T) {
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,devices_count) VALUES($1,3)`, id)
	require.NoError(t, err)
	provider := &intentProvider{fail: true}
	manager := payment.NewManager()
	manager.Register(provider)
	manager.SetDefault(provider.ID())
	svc := NewBillingService(repo, nil, NewPricingService(repo))
	tariff := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	_, err = svc.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", tariff, 3)
	require.Error(t, err)
	_, err = svc.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", tariff, 3)
	require.Error(t, err)
	require.Equal(t, int32(1), provider.calls.Load())
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM checkout_attempts WHERE user_id=$1`, id).Scan(&state))
	require.Equal(t, "unknown", state)
}

func TestCheckoutAbandonKeepsOldPaymentAndAllowsNewChoice(t *testing.T) {
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,devices_count) VALUES($1,3)`, id)
	require.NoError(t, err)
	p := &intentProvider{}
	manager := payment.NewManager()
	manager.Register(p)
	manager.SetDefault(p.ID())
	svc := NewBillingService(repo, nil, NewPricingService(repo))
	tariff := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	first, err := svc.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", tariff, 3)
	require.NoError(t, err)
	_, err = svc.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", tariff, 4)
	require.Error(t, err)
	require.Error(t, repo.AbandonCheckout(ctx, uuid.New(), first.TransactionID))
	require.NoError(t, repo.AbandonCheckout(ctx, id, first.TransactionID))
	second, err := svc.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", tariff, 4)
	require.NoError(t, err)
	require.NotEqual(t, first.TransactionID, second.TransactionID)
	old, err := repo.Payment.GetByTransactionID(ctx, first.TransactionID)
	require.NoError(t, err)
	require.Equal(t, "pending", old.Status)
	history, err := repo.PaymentHistory(ctx, id)
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.NotEmpty(t, history[0].PayURL)
}

func TestCheckoutReleaseRefusesConfirmedPayment(t *testing.T) {
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	provider := &intentProvider{}
	manager := payment.NewManager()
	manager.Register(provider)
	manager.SetDefault(provider.ID())
	svc := NewBillingService(repo, nil, NewPricingService(repo))
	tariff := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	for _, status := range []string{"paid", "provisioning", "fulfilled"} {
		t.Run(status, func(t *testing.T) {
			id := uuid.New()
			_, err := db.Exec(`INSERT INTO users(id,devices_count) VALUES($1,3)`, id)
			require.NoError(t, err)
			invoice, err := svc.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", tariff, 3)
			require.NoError(t, err)
			_, err = db.Exec(`UPDATE payments SET status=$2 WHERE transaction_id=$1`, invoice.TransactionID, status)
			require.NoError(t, err)
			require.Error(t, repo.AbandonCheckout(ctx, id, invoice.TransactionID))
			var attemptState, paymentState string
			require.NoError(t, db.QueryRow(`SELECT c.state,p.status FROM checkout_attempts c JOIN payments p ON p.transaction_id=c.transaction_id WHERE c.transaction_id=$1`, invoice.TransactionID).Scan(&attemptState, &paymentState))
			require.Equal(t, "ready", attemptState)
			require.Equal(t, status, paymentState)
		})
	}
}
