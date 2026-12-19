package service

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"net/url"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"strings"
	"time"
)

// Persist the intent before the provider call. An ambiguous outcome is never
// retried blindly: the operator can recover it by its order reference.
func durableInvoice(ctx context.Context, repo *repository.Repository, provider payment.Provider, user uuid.UUID, target string, request payment.InvoiceRequest, snapshot any, persist func(*repository.Repository, payment.InvoiceResponse) error) (payment.InvoiceResponse, error) {
	var result payment.InvoiceResponse
	err := repo.WithOperationLock(ctx, "checkout:"+user.String(), func(operationCtx context.Context) error {
		ctx := operationCtx
		prior, err := repo.OpenCheckout(ctx, user)
		if err != nil {
			return err
		}
		if prior != nil {
			if prior.State != "ready" {
				return fmt.Errorf("предыдущий запрос оплаты ещё проверяется. Обратитесь в поддержку с номером %s; повторное списание не создаётся", prior.ID)
			}
			if prior.Target != target || prior.Amount != request.Amount {
				return fmt.Errorf("у вас уже есть неоплаченный счёт. Завершите оплату или дождитесь истечения счёта")
			}
			result = payment.InvoiceResponse{TransactionID: prior.TransactionID, PayURL: prior.PayURL, Amount: prior.Amount}
			return nil
		}
		id, err := repo.StartCheckout(ctx, user, target, request.Amount, provider.ID(), snapshot)
		if err != nil {
			var reserved *repository.ReservedDiscountError
			if errors.As(err, &reserved) {
				c := reserved.Checkout
				if c.Target == target && reserved.Status == "pending" && (c.State == "ready" || c.State == "abandoned") && c.TransactionID != "" && c.PayURL != "" {
					result = payment.InvoiceResponse{TransactionID: c.TransactionID, PayURL: c.PayURL, Amount: c.Amount}
					return nil
				}
			}
			return err
		}
		request.OrderID = id.String()
		request.Description += " · Заказ " + id.String()
		result, err = provider.CreateInvoice(ctx, request)
		if err != nil {
			markCtx, markCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			repo.CheckoutUnknown(markCtx, id)
			markCancel()
			return fmt.Errorf("результат создания счёта проверяется. Номер заказа %s: %w", id, err)
		}
		paymentURL, urlErr := url.Parse(result.PayURL)
		if result.TransactionID == "" || urlErr != nil || paymentURL.Scheme != "https" || paymentURL.Host == "" || paymentURL.User != nil {
			markCtx, markCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			repo.CheckoutUnknown(markCtx, id)
			markCancel()
			return fmt.Errorf("провайдер не подтвердил счёт; номер заказа %s", id)
		}
		result.Amount = request.Amount
		return repo.WithTx(ctx, func(tx *repository.Repository) error {
			if err := persist(tx, result); err != nil {
				return err
			}
			return tx.FinishCheckout(ctx, id, result.TransactionID, result.PayURL)
		})
	})
	return result, err
}
func checkoutReturnURL(rawBot, userDomain string) string {
	if strings.HasPrefix(rawBot, "https://") {
		if u, e := url.Parse(rawBot); e == nil && u.Host != "" {
			return rawBot
		}
	}
	if rawBot != "" {
		return "https://t.me/" + strings.TrimPrefix(rawBot, "@")
	}
	if u, e := url.Parse(userDomain); e == nil && u.Scheme == "https" && u.Host != "" {
		return strings.TrimRight(userDomain, "/") + "/dashboard"
	}
	return ""
}
