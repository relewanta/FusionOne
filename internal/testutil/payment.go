package testutil

import (
	"context"
	"fmt"
	"net/http"
	"remnawave-fusion/internal/payment"
)

type PendingProvider struct{}

func NewPendingProvider() *PendingProvider { return &PendingProvider{} }
func (p *PendingProvider) ID() string      { return "test" }

func (p *PendingProvider) ValidateWebhook(r *http.Request) bool {
	return true
}

func (p *PendingProvider) CreateInvoice(ctx context.Context, req payment.InvoiceRequest) (payment.InvoiceResponse, error) {
	return payment.InvoiceResponse{
		TransactionID: "test_" + fmt.Sprint(req.UserID) + "_stub",
		PayURL:        "https://payments.example.test/pay",
	}, nil
}

func (p *PendingProvider) CheckPayment(ctx context.Context, txID string) (payment.Status, float64, error) {
	// Стаб всегда возвращает 0, чтобы хендлер использовал сумму из БД (для тестов)
	return payment.StatusPending, 0, nil
}
