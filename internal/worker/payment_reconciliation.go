package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

const TaskReconcilePayments = "billing:reconcile_pending"

func PurchaseTask(p *repository.Payment) (*asynq.Task, error) {
	payload := FulfillPurchasePayload{UserID: p.UserID, TransactionID: p.TransactionID}
	switch {
	case strings.HasPrefix(p.TargetTariff, "bypass:"):
		if _, err := uuid.Parse(strings.TrimPrefix(p.TargetTariff, "bypass:")); err != nil {
			return nil, err
		}
		payload.TargetType = "bypass"
	case p.TargetTariff == "buy_device":
		payload.TargetType = "device"
	default:
		parts := strings.Split(p.TargetTariff, "|")
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid purchase target")
		}
		if _, err := uuid.Parse(parts[0]); err != nil {
			return nil, err
		}
		devices, err := strconv.Atoi(parts[1])
		if err != nil || devices <= 0 {
			return nil, fmt.Errorf("invalid purchase device count")
		}
		payload.TargetType = "tariff"
		payload.TargetID = parts[0]
		payload.DevicesCount = devices
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TaskFulfillPurchase, data, asynq.Unique(30*time.Minute), asynq.MaxRetry(10), asynq.Timeout(45*time.Second)), nil
}

// ReconcilePendingPayments receives only invoices already stored by the app.
// Provider confirmation and the same row lock as webhooks prevent fake receipts
// and duplicate grants. A queue failure leaves 'paid' for the existing recovery job.
func ReconcilePendingPayments(ctx context.Context, repo *repository.Repository, manager *payment.Manager, enqueue func(context.Context, *asynq.Task) error) error {
	pending, err := repo.PendingPaymentChecks(ctx, 10)
	if err != nil {
		return err
	}
	for _, invoice := range pending {
		if err = ctx.Err(); err != nil {
			return err
		}
		provider := manager.Get(invoice.ProviderID)
		if provider == nil {
			continue
		}
		status, amount, err := provider.CheckPayment(ctx, invoice.TransactionID)
		if err != nil {
			slog.Warn("Payment status check deferred", "provider", invoice.ProviderID, "transaction_id", invoice.TransactionID)
			continue
		}
		if status == payment.StatusFailed {
			if err := repo.Payment.MarkFailed(ctx, invoice.TransactionID); err != nil {
				return err
			}
			continue
		}
		if status != payment.StatusPaid {
			continue
		}
		confirmed, err := service.ConfirmPayment(ctx, repo, invoice.TransactionID, amount, invoice.ProviderID)
		if errors.Is(err, service.ErrPaymentAlreadyProcessed) {
			continue
		}
		if err != nil {
			slog.Warn("Payment confirmation rejected", "transaction_id", invoice.TransactionID)
			continue
		}
		task, err := PurchaseTask(confirmed)
		if err != nil {
			return err
		}
		if err = enqueue(ctx, task); err != nil {
			return err
		}
	}
	return nil
}
