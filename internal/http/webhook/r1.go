package webhook

import (
	"context"
	"errors"
	"net/http"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/payment"
	"time"
)

type canonicalPayments struct {
	decoder *payment.ExactPlatega
	inbox   *v1candidate.MoneyStore
}

// Explicit opt-in binding. A configured-but-failed primary never falls back to
// legacy float processing, a queue ACK or a user-facing payment/grant assertion.
func (h *Handler) WithR1Payments(decoder *payment.ExactPlatega, inbox *v1candidate.MoneyStore) (*Handler, error) {
	if h == nil || decoder == nil || !inbox.WebhookConfigured() {
		return nil, errors.New("canonical_webhook_binding_required")
	}
	copy := *h
	copy.r1Payments = &canonicalPayments{decoder, inbox}
	return &copy, nil
}
func (h *Handler) R1PaymentsBound() bool { return h != nil && h.r1Payments != nil }

func (h *Handler) handleCanonicalWebhook(w http.ResponseWriter, r *http.Request, provider string) {
	if provider != "platega" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !h.r1Payments.decoder.ValidateWebhook(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	event, err := h.r1Payments.decoder.DecodeWebhook(r)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if _, err = h.r1Payments.inbox.RecordWebhook(ctx, event); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	// Authenticated delivery proves neither ownership nor authoritative paid time.
	// Actual verified lookup/time resolution and fulfillment occur after this ACK.
	w.WriteHeader(http.StatusOK)
}
