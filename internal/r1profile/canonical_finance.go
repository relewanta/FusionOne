package r1profile

import (
	"context"
	"errors"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	apphttp "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/http/webhook"
	"remnawave-fusion/internal/payment"
)

type FinanceWorkerConfig struct {
	Poll             v1candidate.PaymentReconcilePolicy `json:"poll"`
	ApplicationBatch int                                `json:"application_batch"`
}

func (s *CanonicalIngress) bindFinance(ctx context.Context, j *v1candidate.AttemptJournal, provider *payment.ExactPlatega, c *FinanceWorkerConfig) error {
	money, err := v1candidate.NewMoneyStore(j)
	if err != nil {
		return ErrStartup
	}
	handler, err := webhook.NewHandler(nil, nil, nil, nil, nil, nil).WithR1Payments(provider, money)
	if err != nil {
		return ErrStartup
	}
	s.receipts, err = apphttp.R1WebhookRoutes(handler)
	if err != nil {
		return ErrStartup
	}
	timing := func(ctx context.Context, status payment.ExactStatus) (v1candidate.ServerPaidTime, error) {
		at, ref, err := provider.SimulatedPaidTime(ctx, status)
		if err != nil {
			return v1candidate.ServerPaidTime{}, err
		}
		_, merchant, transaction, err := status.Values()
		if err != nil {
			return v1candidate.ServerPaidTime{}, err
		}
		return v1candidate.ServerPaidTime{Provider: "platega", Merchant: merchant, Transaction: transaction, Reference: ref, PaidAt: at, Known: true}, nil
	}
	s.paymentCheck = func(ctx context.Context, owner, orderID string) error {
		return money.CheckOrder(ctx, orderID, owner, provider, timing)
	}
	if c == nil {
		return nil
	}
	if c.Poll.RunBudget > 15*time.Second {
		return ErrStartup
	}
	poll, err := v1candidate.VerifiedPaymentPoll(money, provider, timing)
	if err != nil {
		return ErrStartup
	}
	name, merchant := provider.Scope()
	reconciler, err := v1candidate.NewPaymentReconciler(j, name, merchant, c.Poll, poll)
	if err != nil {
		return ErrStartup
	}
	reconciler, err = reconciler.WithReceipts(money, provider, timing)
	if err != nil {
		return ErrStartup
	}
	apply, err := v1candidate.NewPaidApplicationWorker(s.allocator, c.ApplicationBatch, "canonical-paid-application")
	if err != nil {
		return ErrStartup
	}
	if s.quota == nil {
		s.quota, err = v1candidate.NewQuotaStore(ctx, s.allocator)
		if err != nil {
			return ErrStartup
		}
	}
	apply, err = apply.WithQuota(s.quota)
	if err != nil {
		return ErrStartup
	}
	s.finance = func(ctx context.Context) error {
		// Received money remains recoverable during a hold. Only local entitlement
		// application uses the recovery fence; no provider call is made inside it.
		report, receiptErr := reconciler.Run(ctx)
		if report.Failed > 0 && receiptErr == nil {
			receiptErr = errors.New("canonical_receipts_pending")
		}
		applicationErr := withCanonicalSources(ctx, s.security.DB(), func(bound context.Context) error {
			return apply.Run(actor.WithContext(bound, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "canonical-paid-application"}))
		})
		return errors.Join(receiptErr, applicationErr)
	}
	return nil
}
