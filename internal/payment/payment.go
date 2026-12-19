package payment

import (
	"context"
	"net/http"
)

type Status string

const (
	StatusPending Status = "pending"
	StatusPaid    Status = "paid"
	StatusFailed  Status = "failed"
)

type InvoiceRequest struct {
	OrderID     string
	ReturnURL   string
	Amount      float64
	Description string
	UserID      string
	UserName    string
	BotName     string
}

type InvoiceResponse struct {
	TransactionID string
	PayURL        string
	Amount        float64
}

type Provider interface {
	ID() string
	CreateInvoice(ctx context.Context, req InvoiceRequest) (InvoiceResponse, error)
	// SEC-04: Метод проверки платежа теперь возвращает фактическую сумму оплаты
	CheckPayment(ctx context.Context, transactionID string) (Status, float64, error)
	ValidateWebhook(r *http.Request) bool
}

type Manager struct {
	providers map[string]Provider
	defaultID string
}

func NewManager() *Manager {
	return &Manager{providers: make(map[string]Provider)}
}

func (m *Manager) Register(p Provider) {
	m.providers[p.ID()] = p
}

func (m *Manager) Get(id string) Provider {
	return m.providers[id]
}

func (m *Manager) Default() Provider {
	return m.providers[m.defaultID]
}

func (m *Manager) SetDefault(id string) {
	m.defaultID = id
}
