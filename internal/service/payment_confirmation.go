package service

import (
	"context"
	"errors"
	"fmt"
	"math"

	"remnawave-fusion/internal/repository"
)

var ErrPaymentAlreadyProcessed = errors.New("payment already processed")

// ConfirmPayment is shared by authenticated callbacks and authoritative provider
// status polling. It never grants benefits based on a callback payload alone.
func ConfirmPayment(ctx context.Context, repo *repository.Repository, txID string, actualAmount float64, expectedProvider ...string) (*repository.Payment, error) {
	var confirmed *repository.Payment
	err := repo.WithTx(ctx, func(r *repository.Repository) error {
		p, err := r.Payment.GetByTransactionIDForUpdate(ctx, txID)
		if err != nil {
			return err
		}
		if len(expectedProvider) > 0 && expectedProvider[0] != "" {
			provider, err := r.PaymentProvider(ctx, txID)
			if err != nil {
				return err
			}
			if provider != expectedProvider[0] {
				return fmt.Errorf("payment provider mismatch")
			}
		}
		if p.Status == "paid" || p.Status == "provisioning" || p.Status == "fulfilled" {
			return ErrPaymentAlreadyProcessed
		}
		if actualAmount <= 0 || math.IsNaN(actualAmount) || math.IsInf(actualAmount, 0) || math.Abs(actualAmount-p.Amount) > 0.005 {
			return fmt.Errorf("traffic payment amount mismatch")
		}
		marked, err := r.Payment.MarkPaid(ctx, txID)
		if err != nil {
			return err
		}
		if !marked {
			return ErrPaymentAlreadyProcessed
		}
		p.Status = "paid"
		confirmed = p
		return nil
	})
	return confirmed, err
}
