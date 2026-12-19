package admin

import (
	"errors"
	"github.com/hibiken/asynq"
	"net/http"
	"net/url"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/worker"
)

func (h *Handler) HandleOperations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	if queryErr != nil {
		httputil.RespondError(w, 400, "invalid_operation_query")
		return
	}
	if _, present := query["view"]; present {
		if query.Get("view") == "finance_settings" {
			h.handleR1FinanceSettings(w, r, query)
		} else if query.Get("view") == "activation" {
			h.handleR1Activation(w, r, query)
		} else {
			h.handleR1Finance(w, r, query)
		}
		return
	}
	if h.r1Sources != nil || h.r1Operations != nil {
		h.handleR1Operations(w, r)
		return
	}
	if r.Method == "POST" {
		var request struct {
			TransactionID string `json:"transaction_id"`
		}
		if httputil.DecodeJSON(r, w, &request, 1024) != nil || len(request.TransactionID) > 256 {
			httputil.RespondError(w, 400, "Неверный заказ")
			return
		}
		p, err := h.repo.Payment.GetByTransactionID(r.Context(), request.TransactionID)
		if err != nil {
			httputil.RespondError(w, 404, "Заказ не найден")
			return
		}
		if p.Status != "paid" && p.Status != "provisioning" {
			httputil.RespondError(w, 409, "Повтор доступен для оплаченного заказа, ожидающего активации")
			return
		}
		task, err := worker.PurchaseTask(p)
		if err == nil && h.asynqClient != nil {
			_, err = h.asynqClient.EnqueueContext(r.Context(), task)
		} else if h.asynqClient == nil {
			httputil.RespondError(w, 503, "Очередь недоступна")
			return
		}
		if err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
			httputil.RespondError(w, 503, "Не удалось поставить заказ в очередь")
			return
		}
		setAuditSubject(r, p.TransactionID)
		httputil.RespondJSON(w, 202, map[string]bool{"queued": true})
		return
	}
	summary, err := h.repo.OperationsSummary(r.Context())
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить состояние операций")
		return
	}
	httputil.RespondJSON(w, 200, summary)
}
