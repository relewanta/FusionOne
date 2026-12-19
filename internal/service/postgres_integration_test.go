package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"net/url"
	"os"
	"path/filepath"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type integrationVPN struct{ offline atomic.Bool }

func (v *integrationVPN) SyncSubscription(context.Context, uuid.UUID) error {
	if v.offline.Load() {
		return errors.New("simulated VPN outage")
	}
	return nil
}
func (v *integrationVPN) SyncDeviceCount(ctx context.Context, id uuid.UUID) error {
	return v.SyncSubscription(ctx, id)
}
func (v *integrationVPN) AddDays(context.Context, uuid.UUID, int) error { return nil }
func (v *integrationVPN) Client() *remapi.ClientExt                     { return nil }

// Uses an isolated schema in an explicitly supplied disposable PostgreSQL database.
func TestPostgresPaymentRetryAndConcurrentGrant(t *testing.T) {
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set: native PostgreSQL integration not run")
	}
	base, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer base.Close()
	schema := "fusion_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = base.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	defer base.Exec("DROP SCHEMA " + schema + " CASCADE")
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	q := parsed.Query()
	q.Set("search_path", schema+",public")
	parsed.RawQuery = q.Encode()
	db, err := sql.Open("postgres", parsed.String())
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(12)
	files, err := filepath.Glob("../db/migrations/*.sql")
	require.NoError(t, err)
	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, file)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	repo := repository.New(db)
	vpn := &integrationVPN{}
	vpn.offline.Store(true)
	billing := NewBillingService(repo, vpn, nil)
	userID := uuid.New()
	tariffID := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	start := time.Now().UTC().AddDate(0, 0, 10).Truncate(time.Second)
	_, err = db.ExecContext(ctx, "INSERT INTO users(id,expire_at,devices_count) VALUES($1,$2,3)", userID, start)
	require.NoError(t, err)
	tariff, err := repo.Tariff.GetByID(ctx, tariffID)
	require.NoError(t, err)
	txID := uuid.NewString()
	require.NoError(t, repo.CreatePaymentSnapshot(ctx, txID, userID, 199, tariffID.String()+"|3", tariff, "platega"))
	_, err = repo.Payment.MarkPaid(ctx, txID)
	require.NoError(t, err)
	// Editing tariff duration after invoice issuance must not change purchased days.
	_, err = db.ExecContext(ctx, "UPDATE tariffs SET duration_days=1 WHERE id=$1", tariffID)
	require.NoError(t, err)
	require.Error(t, billing.ExecuteSubscriptionPurchase(ctx, txID, userID, tariffID, 3))
	p, err := repo.Payment.GetByTransactionID(ctx, txID)
	require.NoError(t, err)
	require.Equal(t, "provisioning", p.Status)
	u, err := repo.User.GetByID(ctx, userID)
	require.NoError(t, err)
	require.True(t, start.AddDate(0, 0, 30).Equal(u.ExpireAt.Time))
	vpn.offline.Store(false)
	errs := make(chan error, 12)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- billing.ExecuteSubscriptionPurchase(ctx, txID, userID, tariffID, 3) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	u, err = repo.User.GetByID(ctx, userID)
	require.NoError(t, err)
	require.True(t, start.AddDate(0, 0, 30).Equal(u.ExpireAt.Time), "retry must not add purchased days twice")
	p, err = repo.Payment.GetByTransactionID(ctx, txID)
	require.NoError(t, err)
	require.Equal(t, "fulfilled", p.Status)
	// Competing distinct grants serialize against the same subscription row.
	benefit := NewBenefitService(&config.Config{TrialDays: 3}, repo, vpn, nil)
	errs = make(chan error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			errs <- benefit.GrantBenefit(ctx, userID, fmt.Sprintf("integration_%d", n), "test", 1)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	u, err = repo.User.GetByID(ctx, userID)
	require.NoError(t, err)
	require.True(t, start.AddDate(0, 0, 40).Equal(u.ExpireAt.Time), "parallel grants must retain all days")
	require.Error(t, billing.ExecuteSubscriptionPurchase(ctx, txID, uuid.New(), tariffID, 3), "existing payment cannot activate another owner")
	require.Error(t, billing.ExecuteSubscriptionPurchase(ctx, txID, userID, tariffID, 99), "retry cannot change purchased devices")

	// A failed initial grant restores NULL expiry and device count atomically;
	// the grant can then be retried without consuming the one-time trial.
	trialID := uuid.New()
	_, err = db.ExecContext(ctx, "INSERT INTO users(id,devices_count) VALUES($1,0)", trialID)
	require.NoError(t, err)
	settings, e := repository.LoadSettings(ctx, repo.Settings, &config.Config{TrialDays: 3})
	require.NoError(t, e)
	require.NoError(t, repo.RecordLegalAcceptance(ctx, trialID, settings.LegalVersion(), "web", map[string]string{}, 3, 3, 0))
	vpn.offline.Store(true)
	require.Error(t, benefit.GrantInitialBenefit(ctx, trialID))
	trial, err := repo.User.GetByID(ctx, trialID)
	require.NoError(t, err)
	require.False(t, trial.ExpireAt.Valid)
	require.Zero(t, trial.DevicesCount)
	var grants int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM user_benefits WHERE user_id=$1", trialID).Scan(&grants))
	require.Zero(t, grants)
	vpn.offline.Store(false)
	require.NoError(t, benefit.GrantInitialBenefit(ctx, trialID))
	trial, err = repo.User.GetByID(ctx, trialID)
	require.NoError(t, err)
	require.True(t, trial.ExpireAt.Valid)
	require.Equal(t, 3, trial.DevicesCount)

	// A failed older sync must not undo a later, committed grant.
	before := *trial
	laterExpire := trial.ExpireAt.Time.AddDate(0, 0, 1)
	require.NoError(t, repo.User.UpdateExpireAt(ctx, trialID, laterExpire))
	require.Error(t, repo.RevokeBenefitGrant(ctx, 0, &before, trial.ExpireAt.Time, 3))
	trial, err = repo.User.GetByID(ctx, trialID)
	require.NoError(t, err)
	require.True(t, laterExpire.Equal(trial.ExpireAt.Time))
}
