package web

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/worker"
	"strings"
	"time"
)

// Only the authenticated owner can read an invoice; no provider calls on GET.
func (h *Handler) HandlePaymentStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Unauthorized")
		return
	}
	txID := r.PathValue("id")
	if len(txID) == 0 || len(txID) > 256 {
		httputil.RespondError(w, 400, "Неверный счёт")
		return
	}
	p, err := h.repo.Payment.GetByTransactionID(r.Context(), txID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && p.UserID != id) {
		httputil.RespondError(w, 404, "Счёт не найден")
		return
	}
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось проверить оплату")
		return
	}
	kind := "subscription"
	if p.TargetTariff == "buy_device" {
		kind = "device"
	}
	if strings.HasPrefix(p.TargetTariff, "bypass:") {
		kind = "bypass"
	}
	httputil.RespondJSON(w, 200, map[string]interface{}{"id": p.TransactionID, "status": p.Status, "amount": p.Amount, "kind": kind})
}

func (h *Handler) HandlePaymentHistory(w http.ResponseWriter, r *http.Request) {
	id, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Войдите заново")
		return
	}
	entries, err := h.repo.PaymentHistory(r.Context(), id)
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить платежи")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httputil.RespondJSON(w, 200, entries)
}
func (h *Handler) HandleRotateSubscription(w http.ResponseWriter, r *http.Request) {
	id, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Войдите заново")
		return
	}
	var request struct {
		Confirm bool `json:"confirm"`
	}
	if httputil.DecodeJSON(r, w, &request, 1024) != nil || !request.Confirm {
		httputil.RespondError(w, 400, "Подтвердите замену ссылки")
		return
	}
	if !h.state.IncrementRateLimitContext(r.Context(), "rotate:"+id.String(), 3, time.Hour) {
		httputil.RespondError(w, 429, "Ссылка уже обновлялась. Повторите позже.")
		return
	}
	bytes := make([]byte, 32)
	if _, err = rand.Read(bytes); err != nil {
		httputil.RespondError(w, 500, "Не удалось создать ссылку")
		return
	}
	if err = h.repo.RotateSubscription(r.Context(), id, hex.EncodeToString(bytes)); err != nil {
		httputil.RespondError(w, 503, "Ссылка не изменена. Повторите попытку.")
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}

func (h *Handler) HandleAbandonPayment(w http.ResponseWriter, r *http.Request) {
	id, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Войдите заново")
		return
	}
	var request struct {
		TransactionID string `json:"transaction_id"`
	}
	if httputil.DecodeJSON(r, w, &request, 1024) != nil || len(request.TransactionID) == 0 || len(request.TransactionID) > 256 {
		httputil.RespondError(w, 400, "Неверный счёт")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if h.state != nil && !h.state.IncrementRateLimitContext(r.Context(), "checkout-change:"+id.String(), 10, time.Minute) {
		httputil.RespondError(w, 429, "Слишком много попыток. Подождите немного.")
		return
	}
	previous, released, err := service.PrepareCheckoutChange(r.Context(), h.repo, h.payManager, id, request.TransactionID)
	if errors.Is(err, sql.ErrNoRows) {
		httputil.RespondError(w, 404, "Счёт не найден")
		return
	}
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось проверить предыдущую оплату. Попробуйте ещё раз.")
		return
	}
	if previous.Status == "paid" && h.paymentQueue != nil {
		// Same durable fulfillment path as webhooks; the recovery job covers a
		// transient queue failure. Never create another invoice in this branch.
		if task, taskErr := worker.PurchaseTask(previous); taskErr == nil {
			_, _ = h.paymentQueue.EnqueueContext(r.Context(), task)
		}
	}
	httputil.RespondJSON(w, 200, map[string]interface{}{"success": released, "status": previous.Status})
}
