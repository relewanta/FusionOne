package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
)

// PrepareCheckoutChange checks the original provider before releasing a choice.
// It does not cancel the provider's invoice or erase its payment snapshot.
// Webhooks use the same payment row lock, so a concurrently confirmed payment
// cannot be released. An unavailable/unknown provider never permits a new bill.
func PrepareCheckoutChange(ctx context.Context, repo *repository.Repository, manager *payment.Manager, user uuid.UUID, txID string) (*repository.Payment, bool, error) {
	var current *repository.Payment
	released := false
	err := repo.WithOperationLock(ctx, "checkout:"+user.String(), func(ctx context.Context) error {
		var err error
		current, err = repo.Payment.GetByTransactionID(ctx, txID)
		if err != nil {
			return err
		}
		if current.UserID != user {
			return sql.ErrNoRows
		}
		if paymentSettled(current.Status) {
			return nil
		}
		providerID, err := repo.PaymentProvider(ctx, txID)
		if err != nil {
			return err
		}
		if manager == nil {
			return fmt.Errorf("payment manager unavailable")
		}
		provider := manager.Get(providerID)
		if provider == nil {
			return fmt.Errorf("payment provider unavailable")
		}
		status, amount, err := provider.CheckPayment(ctx, txID)
		if err != nil {
			return err
		}
		switch status {
		case payment.StatusPaid:
			_, err = ConfirmPayment(ctx, repo, txID, amount, providerID)
			if err != nil && !errors.Is(err, ErrPaymentAlreadyProcessed) {
				return err
			}
			current, err = repo.Payment.GetByTransactionID(ctx, txID)
			return err
		case payment.StatusPending, payment.StatusFailed:
			if err = repo.AbandonCheckout(ctx, user, txID); err != nil {
				// A webhook may have confirmed the payment during the provider request.
				var readErr error
				current, readErr = repo.Payment.GetByTransactionID(ctx, txID)
				if readErr == nil && paymentSettled(current.Status) {
					return nil
				}
				return err
			}
			released = true
			return nil
		default:
			return fmt.Errorf("unrecognized payment status")
		}
	})
	return current, released, err
}

func paymentSettled(status string) bool {
	return status == "paid" || status == "provisioning" || status == "fulfilled"
}
