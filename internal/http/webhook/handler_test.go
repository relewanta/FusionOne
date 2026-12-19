package webhook

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"remnawave-fusion/internal/testutil"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
)

type callbackStatusProvider struct {
	status payment.Status
	err    error
}

func (*callbackStatusProvider) ID() string                         { return "test-provider" }
func (*callbackStatusProvider) ValidateWebhook(*http.Request) bool { return true }
func (*callbackStatusProvider) CreateInvoice(context.Context, payment.InvoiceRequest) (payment.InvoiceResponse, error) {
	return payment.InvoiceResponse{}, errors.New("unused")
}
func (p *callbackStatusProvider) CheckPayment(context.Context, string) (payment.Status, float64, error) {
	return p.status, 1, p.err
}

func TestCallbackDoesNotAcknowledgeTransientFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status payment.Status
		apiErr error
		code   int
	}{
		{"provider unavailable", payment.StatusFailed, errors.New("provider outage"), 503},
		{"unconfirmed invoice despite callback payload", payment.StatusPending, nil, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := payment.NewManager()
			manager.Register(&callbackStatusProvider{status: tc.status, err: tc.apiErr})
			h := &Handler{payManager: manager}
			request := httptest.NewRequest("POST", "/payment/webhook", strings.NewReader(`{"id":"invoice","status":"CONFIRMED"}`))
			response := httptest.NewRecorder()
			h.HandleWebhook(response, request, "test-provider")
			require.Equal(t, tc.code, response.Code)
		})
	}
}

func TestConfirmedCallbackQueueFailureIsRetryable(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	manager := payment.NewManager()
	manager.Register(&callbackStatusProvider{status: payment.StatusPaid})
	h := &Handler{payManager: manager, repo: repository.New(db)}
	id := uuid.New()
	tx := "invoice"
	target := "bypass:" + uuid.NewString()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT transaction_id, user_id, amount").WithArgs(tx).WillReturnRows(sqlmock.NewRows([]string{"transaction_id", "user_id", "amount", "status", "target_tariff", "created_at", "order_snapshot"}).AddRow(tx, id, 1, "pending", target, time.Now(), nil))
	mock.ExpectQuery("SELECT provider_id FROM payments").WithArgs(tx).WillReturnRows(sqlmock.NewRows([]string{"provider_id"}).AddRow("test-provider"))
	mock.ExpectExec("UPDATE payments SET status = 'paid'").WithArgs(tx).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	response := httptest.NewRecorder()
	h.HandleWebhook(response, httptest.NewRequest("POST", "/payment/webhook", strings.NewReader(`{"id":"invoice"}`)), "test-provider")
	require.Equal(t, 503, response.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestBypassPaymentRequiresExactAmount(t *testing.T) {
	for _, amount := range []float64{0, 9, 11} {
		t.Run(fmt.Sprint(amount), func(t *testing.T) {
			h, _, _, mock := setupWebhookTestEnv(t)
			id := uuid.New()
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT transaction_id, user_id, amount").WithArgs("traffic-invoice").WillReturnRows(sqlmock.NewRows([]string{"transaction_id", "user_id", "amount", "status", "target_tariff", "created_at", "order_snapshot"}).AddRow("traffic-invoice", id, 10, "pending", "bypass:"+uuid.NewString(), time.Now(), nil))
			mock.ExpectRollback()
			h.ProcessPaymentSuccess("traffic-invoice", amount)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func setupWebhookTestEnv(t *testing.T) (*Handler, *config.Config, *payment.Manager, sqlmock.Sqlmock) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)

	cfg := &config.Config{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1,"date":1500000000,"chat":{"id":123,"type":"private"}}}`))
	}))
	t.Cleanup(func() { server.Close() })

	bot, err := tele.NewBot(tele.Settings{
		Token:  "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11",
		URL:    server.URL,
		Client: server.Client(),
	})
	require.NoError(t, err)

	payManager := payment.NewManager()
	payManager.Register(testutil.NewPendingProvider())
	payManager.SetDefault("test")

	repo := repository.New(db)
	h := &Handler{
		cfg:        cfg,
		repo:       repo,
		payManager: payManager,
		teleBot:    bot,
	}
	return h, cfg, payManager, mock
}

func TestProcessPaymentSuccess_Idempotency(t *testing.T) {
	h, _, _, mock := setupWebhookTestEnv(t)
	txID := "tx_unique_platega_123"
	userID := uuid.New()
	tariffID := uuid.New()

	t.Run("Успешная отметка платежа как оплаченного без манипуляций с балансом", func(t *testing.T) {
		mock.ExpectBegin()

		mock.ExpectQuery(regexp.QuoteMeta("SELECT transaction_id, user_id, amount, status, target_tariff, created_at, order_snapshot FROM payments WHERE transaction_id = $1")).
			WithArgs(txID).
			WillReturnRows(sqlmock.NewRows([]string{"transaction_id", "user_id", "amount", "status", "target_tariff", "created_at", "order_snapshot"}).
				AddRow(txID, userID, 199.0, "pending", tariffID.String()+"|3", time.Now(), nil))

		mock.ExpectExec(regexp.QuoteMeta("UPDATE payments SET status = 'paid', paid_at = COALESCE(paid_at,NOW()) WHERE transaction_id = $1 AND status IN ('pending','failed','expired')")).
			WithArgs(txID).
			WillReturnResult(sqlmock.NewResult(1, 1))

		mock.ExpectCommit()

		h.ProcessPaymentSuccess(txID, 199.0)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Игнорирование повторного вебхука (статус уже paid)", func(t *testing.T) {
		mock.ExpectBegin()

		mock.ExpectQuery(regexp.QuoteMeta("SELECT transaction_id, user_id, amount, status, target_tariff, created_at, order_snapshot FROM payments WHERE transaction_id = $1")).
			WithArgs(txID).
			WillReturnRows(sqlmock.NewRows([]string{"transaction_id", "user_id", "amount", "status", "target_tariff", "created_at", "order_snapshot"}).
				AddRow(txID, userID, 199.0, "paid", tariffID.String()+"|3", time.Now(), nil))

		mock.ExpectRollback()

		h.ProcessPaymentSuccess(txID, 199.0)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
