package worker

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

type reconcileProvider struct {
	states   map[string]payment.Status
	failures map[string]bool
}

func (p *reconcileProvider) ID() string { return "test-provider" }
func (p *reconcileProvider) CreateInvoice(context.Context, payment.InvoiceRequest) (payment.InvoiceResponse, error) {
	return payment.InvoiceResponse{}, errors.New("unused")
}
func (p *reconcileProvider) CheckPayment(_ context.Context, id string) (payment.Status, float64, error) {
	if p.failures[id] {
		return payment.StatusFailed, 0, errors.New("simulated provider outage")
	}
	return p.states[id], 1, nil
}
func (p *reconcileProvider) ValidateWebhook(*http.Request) bool { return false }

type reconcileVPN struct{}

func (*reconcileVPN) SyncSubscription(context.Context, uuid.UUID) error { return nil }
func (*reconcileVPN) SyncDeviceCount(context.Context, uuid.UUID) error  { return nil }
func (*reconcileVPN) AddDays(context.Context, uuid.UUID, int) error     { return nil }
func (*reconcileVPN) Client() *remapi.ClientExt                         { return nil }

func reconciliationTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set")
	}
	base, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schema := "reconcile_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = base.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = base.Exec("DROP SCHEMA " + schema + " CASCADE"); _ = base.Close() })
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	q := parsed.Query()
	q.Set("search_path", schema+",public")
	parsed.RawQuery = q.Encode()
	db, err := sql.Open("postgres", parsed.String())
	require.NoError(t, err)
	db.SetMaxOpenConns(12)
	t.Cleanup(func() { _ = db.Close() })
	files, err := filepath.Glob("../db/migrations/*.sql")
	require.NoError(t, err)
	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, file)
	}
	return db
}

func TestPostgresReconciliationRecoversMissingCallbackExactlyOnce(t *testing.T) {
	db := reconciliationTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	id := uuid.New()
	start := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
	_, err := db.Exec("INSERT INTO users(id,expire_at,devices_count) VALUES($1,$2,3)", id, start)
	require.NoError(t, err)
	tariffID := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	tariff, err := repo.Tariff.GetByID(ctx, tariffID)
	require.NoError(t, err)
	provider := &reconcileProvider{states: map[string]payment.Status{}, failures: map[string]bool{}}
	manager := payment.NewManager()
	manager.Register(provider)
	invoice := func(status payment.Status, offline bool) string {
		tx := uuid.NewString()
		require.NoError(t, repo.CreatePaymentSnapshot(ctx, tx, id, 1, tariffID.String()+"|3", tariff, provider.ID()))
		_, err = db.Exec("UPDATE payments SET created_at=NOW()-INTERVAL '3 minutes' WHERE transaction_id=$1", tx)
		require.NoError(t, err)
		provider.states[tx] = status
		provider.failures[tx] = offline
		return tx
	}
	confirmed := invoice(payment.StatusPaid, false)
	pending := invoice(payment.StatusPending, false)
	offline := invoice(payment.StatusPaid, true)
	billing := service.NewBillingService(repo, &reconcileVPN{}, nil)
	fulfill := HandleFulfillPurchaseTask(nil, repo, &service.Services{Billing: billing}, nil)
	var mu sync.Mutex
	tasks := 0
	enqueue := func(ctx context.Context, task *asynq.Task) error {
		mu.Lock()
		tasks++
		mu.Unlock()
		return fulfill(ctx, task)
	}
	// No callback was delivered. Polling confirms the stored invoice and grants it.
	require.NoError(t, ReconcilePendingPayments(ctx, repo, manager, enqueue))
	p, err := repo.Payment.GetByTransactionID(ctx, confirmed)
	require.NoError(t, err)
	require.Equal(t, "fulfilled", p.Status)
	u, err := repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, start.AddDate(0, 0, tariff.DurationDays).Equal(u.ExpireAt.Time))
	for _, tx := range []string{pending, offline} {
		p, err = repo.Payment.GetByTransactionID(ctx, tx)
		require.NoError(t, err)
		require.Equal(t, "pending", p.Status)
	}
	require.Equal(t, 1, tasks)
	// Concurrent future checks and a late callback cannot extend the subscription again.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- ReconcilePendingPayments(ctx, repo, manager, enqueue) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	_, err = service.ConfirmPayment(ctx, repo, confirmed, 1)
	require.ErrorIs(t, err, service.ErrPaymentAlreadyProcessed)
	require.Equal(t, 1, tasks)
	// Losing Redis after confirmation leaves a durable paid invoice for existing recovery.
	queueLost := invoice(payment.StatusPaid, false)
	queueErr := errors.New("queue unavailable")
	require.ErrorIs(t, ReconcilePendingPayments(ctx, repo, manager, func(context.Context, *asynq.Task) error { return queueErr }), queueErr)
	p, err = repo.Payment.GetByTransactionID(ctx, queueLost)
	require.NoError(t, err)
	require.Equal(t, "paid", p.Status)
	stuck, err := repo.Payment.GetStuckPayments(ctx, 0)
	require.NoError(t, err)
	require.Len(t, stuck, 1)
	task, err := PurchaseTask(&stuck[0])
	require.NoError(t, err)
	require.NoError(t, fulfill(ctx, task))
	u, err = repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, start.AddDate(0, 0, 2*tariff.DurationDays).Equal(u.ExpireAt.Time))
}
