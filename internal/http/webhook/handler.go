package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/hibiken/asynq"
	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/worker"
)

type Handler struct {
	r1Payments  *canonicalPayments
	cfg         *config.Config
	repo        *repository.Repository
	services    *service.Services
	payManager  *payment.Manager
	asynqClient *asynq.Client
	teleBot     *tele.Bot
}

func NewHandler(
	cfg *config.Config,
	repo *repository.Repository,
	services *service.Services,
	payManager *payment.Manager,
	asynqClient *asynq.Client,
	teleBot *tele.Bot,
) *Handler {
	return &Handler{
		cfg:         cfg,
		repo:        repo,
		services:    services,
		payManager:  payManager,
		asynqClient: asynqClient,
		teleBot:     teleBot,
	}
}

func (h *Handler) ProcessPaymentSuccess(txID string, actualAmount float64) {
	if err := h.processPaymentSuccess(context.Background(), txID, actualAmount); err != nil && !errors.Is(err, service.ErrPaymentAlreadyProcessed) {
		slog.Warn("Payment processing deferred", "transaction_id", txID)
	}
}

func (h *Handler) processPaymentSuccess(ctx context.Context, txID string, actualAmount float64, providerID ...string) error {
	confirmed, err := service.ConfirmPayment(ctx, h.repo, txID, actualAmount, providerID...)
	if err != nil {
		return err
	}
	task, err := worker.PurchaseTask(confirmed)
	if err != nil {
		return err
	}
	if h.asynqClient == nil {
		return fmt.Errorf("payment queue unavailable")
	}
	_, err = h.asynqClient.EnqueueContext(ctx, task)
	return err
}

func (h *Handler) HandleWebhook(w http.ResponseWriter, r *http.Request, providerID string) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	if h.r1Payments != nil {
		h.handleCanonicalWebhook(w, r, providerID)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	provider := h.payManager.Get(providerID)
	if provider == nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	if !provider.ValidateWebhook(r) {
		slog.Warn("Invalid webhook signature", "provider", providerID)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	var payload struct {
		ID            string `json:"id"`
		TransactionID string `json:"transactionId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	txID := payload.ID
	if txID == "" {
		txID = payload.TransactionID
	}

	if txID == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	status, actualAmount, err := provider.CheckPayment(r.Context(), txID)
	if err != nil {
		slog.Warn("Payment provider status check failed", "provider", providerID, "transaction_id", txID)
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if status != payment.StatusPaid {
		w.WriteHeader(http.StatusOK)
		return
	}

	if err = h.processPaymentSuccess(r.Context(), txID, actualAmount, providerID); err != nil && !errors.Is(err, service.ErrPaymentAlreadyProcessed) {
		slog.Warn("Payment processing deferred", "transaction_id", txID)
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}
