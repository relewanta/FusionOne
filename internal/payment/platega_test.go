package payment

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPlategaProvider_ValidateWebhook(t *testing.T) {
	validMID := "merchant_123"
	validSecret := "secret_abc_456"

	t.Run("Успешная валидация корректных заголовков", func(t *testing.T) {
		p := NewPlategaProvider(validMID, validSecret)
		req := httptest.NewRequest(http.MethodPost, "/payment/webhook/platega", nil)
		req.Header.Set("X-MerchantId", validMID)
		req.Header.Set("X-Secret", validSecret)

		assert.True(t, p.ValidateWebhook(req))
	})

	t.Run("Отказ при неверном X-Secret", func(t *testing.T) {
		p := NewPlategaProvider(validMID, validSecret)
		req := httptest.NewRequest(http.MethodPost, "/payment/webhook/platega", nil)
		req.Header.Set("X-MerchantId", validMID)
		req.Header.Set("X-Secret", "wrong_secret")

		assert.False(t, p.ValidateWebhook(req))
	})

	t.Run("Отказ при неверном X-MerchantId", func(t *testing.T) {
		p := NewPlategaProvider(validMID, validSecret)
		req := httptest.NewRequest(http.MethodPost, "/payment/webhook/platega", nil)
		req.Header.Set("X-MerchantId", "wrong_merchant")
		req.Header.Set("X-Secret", validSecret)

		assert.False(t, p.ValidateWebhook(req))
	})

	t.Run("Отказ если секрет не задан", func(t *testing.T) {
		p := NewPlategaProvider("", "")
		req := httptest.NewRequest(http.MethodPost, "/payment/webhook/platega", nil)

		assert.False(t, p.ValidateWebhook(req))
	})
}

func TestPlategaProvider_CreateInvoice(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "m_test_id", r.Header.Get("X-MerchantId"))
		assert.Equal(t, "s_test_secret", r.Header.Get("X-Secret"))

		var req plategaReq
		err := json.NewDecoder(r.Body).Decode(&req)
		assert.NoError(t, err)
		assert.Equal(t, 150.0, req.PaymentDetails.Amount)
		assert.Equal(t, "RUB", req.PaymentDetails.Currency)
		assert.Equal(t, "fixture-order-reference", req.Payload)

		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(plategaRes{
			TransactionID: "tx_platega_999",
			Redirect:      "https://pay.platega.io/process/tx_platega_999",
		})
	}))
	defer server.Close()

	p := NewPlategaProvider("m_test_id", "s_test_secret")
	p.client = server.Client()
	p.baseURL = server.URL

	invReq := InvoiceRequest{
		OrderID:     "fixture-order-reference",
		Amount:      150.0,
		Description: "Оплата подписки",
		UserID:      "12345",
		UserName:    "johndoe",
		BotName:     "my_vpn_bot",
	}

	res, err := p.CreateInvoice(context.Background(), invReq)
	assert.NoError(t, err)
	assert.Equal(t, "tx_platega_999", res.TransactionID)
	assert.Equal(t, "https://pay.platega.io/process/tx_platega_999", res.PayURL)
	assert.Equal(t, "platega", p.ID())
}

func TestPlategaProvider_CheckPayment(t *testing.T) {
	t.Run("Маппинг статуса CONFIRMED и извлечение суммы", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "GET", r.Method)

			res := statusRes{Status: "CONFIRMED"}
			res.PaymentDetails.Amount = 250.0
			res.PaymentDetails.Currency = "RUB"
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(res)
		}))
		defer server.Close()

		p := NewPlategaProvider("m_test", "s_test")
		p.client = server.Client()
		p.baseURL = server.URL

		status, amount, err := p.CheckPayment(context.Background(), "test")
		assert.NoError(t, err)
		assert.Equal(t, StatusPaid, status)
		assert.Equal(t, 250.0, amount)
	})
}

func TestPlategaProviderUnknownStatusIsNotUnpaid(t *testing.T) {
	for _, state := range []string{"PENDING", "CANCELED", "", "PROCESSING", "NEW_STATUS"} {
		t.Run(state, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(statusRes{Status: state})
			}))
			defer server.Close()
			p := NewPlategaProvider("test", "test")
			p.baseURL = server.URL
			status, _, err := p.CheckPayment(context.Background(), "test")
			if state == "PENDING" {
				assert.NoError(t, err)
				assert.Equal(t, StatusPending, status)
			} else if state == "CANCELED" {
				assert.NoError(t, err)
				assert.Equal(t, StatusFailed, status)
			} else {
				assert.Error(t, err)
			}
		})
	}
}
