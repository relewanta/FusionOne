package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
)

type changeProvider struct {
	intentProvider
	status  payment.Status
	amount  float64
	err     error
	checks  int
	onCheck func()
}

func (p *changeProvider) CheckPayment(context.Context, string) (payment.Status, float64, error) {
	p.checks++
	if p.onCheck != nil {
		p.onCheck()
	}
	return p.status, p.amount, p.err
}
func TestAutomaticCheckoutChange(t *testing.T) {
	for _, scenario := range []string{"pending", "failed", "paid", "paid-wrong-amount", "provider-offline", "unknown-status", "provider-missing", "other-owner", "already-paid", "webhook-during-check"} {
		t.Run(scenario, func(t *testing.T) {
			db := bypassTestDB(t)
			repo := repository.New(db)
			ctx := context.Background()
			user := uuid.New()
			_, err := db.Exec(`INSERT INTO users(id,devices_count) VALUES($1,3)`, user)
			require.NoError(t, err)
			provider := &changeProvider{status: payment.StatusPending}
			manager := payment.NewManager()
			manager.Register(provider)
			manager.SetDefault(provider.ID())
			svc := NewBillingService(repo, nil, NewPricingService(repo))
			invoice, err := svc.CreateSubscriptionInvoiceForDevices(ctx, manager, user, "", "", uuid.MustParse("00000000-0000-0000-0000-000000000001"), 3)
			require.NoError(t, err)
			provider.amount = invoice.FinalPrice
			requestUser := user
			switch scenario {
			case "paid":
				provider.status = payment.StatusPaid
			case "failed":
				provider.status = payment.StatusFailed
			case "paid-wrong-amount":
				provider.status = payment.StatusPaid
				provider.amount += 1
			case "provider-offline":
				provider.err = errors.New("provider timeout")
			case "unknown-status":
				provider.status = payment.Status("unknown")
			case "provider-missing":
				manager = payment.NewManager()
			case "other-owner":
				requestUser = uuid.New()
			case "already-paid":
				_, err = db.Exec(`UPDATE payments SET status='paid' WHERE transaction_id=$1`, invoice.TransactionID)
				require.NoError(t, err)
			case "webhook-during-check":
				provider.onCheck = func() {
					_, err := ConfirmPayment(ctx, repo, invoice.TransactionID, invoice.FinalPrice, provider.ID())
					require.NoError(t, err)
				}
			}
			current, released, err := PrepareCheckoutChange(ctx, repo, manager, requestUser, invoice.TransactionID)
			wantError := scenario == "provider-offline" || scenario == "paid-wrong-amount" || scenario == "unknown-status" || scenario == "provider-missing" || scenario == "other-owner"
			if wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			wantRelease := scenario == "pending" || scenario == "failed"
			require.Equal(t, wantRelease, released)
			var attemptState, paymentState string
			require.NoError(t, db.QueryRow(`SELECT c.state,p.status FROM checkout_attempts c JOIN payments p ON p.transaction_id=c.transaction_id WHERE c.transaction_id=$1`, invoice.TransactionID).Scan(&attemptState, &paymentState))
			if wantRelease {
				require.Equal(t, "abandoned", attemptState)
			} else {
				require.Equal(t, "ready", attemptState)
			}
			if scenario == "paid" || scenario == "already-paid" || scenario == "webhook-during-check" {
				require.Equal(t, "paid", paymentState)
				require.Equal(t, "paid", current.Status)
			} else {
				require.Equal(t, "pending", paymentState)
			}
			if scenario == "other-owner" || scenario == "already-paid" || scenario == "provider-missing" {
				require.Zero(t, provider.checks)
			} else {
				require.Equal(t, 1, provider.checks)
			}
			require.Equal(t, int32(1), provider.calls.Load(), "checking never creates another invoice")
		})
	}
}
