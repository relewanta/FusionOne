package service

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
)

type trialBypassVPN struct {
	IVPNService
	bypass *BypassService
}

func (v trialBypassVPN) SyncSubscription(ctx context.Context, id uuid.UUID) error {
	return v.bypass.Sync(ctx, id)
}

func TestTrialBypassAllowanceRetryAndExhaustion(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	ctx := context.Background()
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id)VALUES($1)`, id)
	require.NoError(t, err)
	squad := uuid.New()
	require.NoError(t, repo.Bypass.SaveConfig(ctx, repository.BypassConfig{Enabled: true, SquadIDs: []uuid.UUID{squad}}))
	require.NoError(t, repo.Settings.SetMultiple(ctx, map[string]string{"terms_url": "https://example.test/terms", "privacy_url": "https://example.test/privacy", "trial_enabled": "true", "trial_days": "3", "trial_devices": "2", "trial_bypass_gb": "5"}))
	cfg := &config.Config{}
	settings, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	onboarding := NewOnboardingService(repo, cfg)
	require.NoError(t, onboarding.Accept(ctx, id, settings.LegalVersion(), "miniapp"))
	// A later campaign edit cannot increase an already queued allowance.
	require.NoError(t, repo.Settings.Set(ctx, "trial_bypass_gb", "10"))
	state, err := repo.InitialTrialState(ctx, id)
	require.NoError(t, err)
	require.EqualValues(t, 5e9, state.BypassBytes)
	panel := &testBypassPanel{offline: true}
	bypass := NewBypassService(repo, panel)
	benefits := NewBenefitService(cfg, repo, trialBypassVPN{bypass: bypass}, bypass)
	require.Error(t, benefits.GrantInitialBenefit(ctx, id))
	account, err := repo.Bypass.Account(ctx, id, false)
	require.NoError(t, err)
	require.EqualValues(t, 5e9, account.PurchasedBytes)
	user, err := repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	expiry := user.ExpireAt.Time
	require.True(t, user.ExpireAt.Valid)
	panel.mu.Lock()
	panel.offline = false
	panel.mu.Unlock()
	require.NoError(t, benefits.GrantInitialBenefit(ctx, id))
	panel.mu.Lock()
	require.EqualValues(t, 5e9, panel.state.LimitBytes)
	require.True(t, panel.state.Active)
	require.Equal(t, 2, panel.state.Devices)
	require.Equal(t, []uuid.UUID{squad}, panel.state.SquadIDs)
	require.Equal(t, "NO_RESET", panel.user.TrafficLimitStrategy)
	panel.mu.Unlock()
	var wg sync.WaitGroup
	failures := make(chan error, 12)
	for range 12 {
		wg.Go(func() { _, err := repo.GrantInitialTrialBypass(ctx, id, 5e9); failures <- err })
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}
	account, err = repo.Bypass.Account(ctx, id, false)
	require.NoError(t, err)
	require.EqualValues(t, 5e9, account.PurchasedBytes)
	user, err = repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, expiry, user.ExpireAt.Time)
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM trial_bypass_grants WHERE user_id=$1`, id).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM payments WHERE user_id=$1`, id).Scan(&count))
	require.Zero(t, count, "free allowance must not fabricate a payment")
	// The node's actual quota disables only bypass, preserving ordinary trial access.
	panel.mu.Lock()
	panel.user.UsedBytes = 5e9
	panel.user.LifetimeBytes = 5e9
	panel.user.Status = "LIMITED"
	panel.mu.Unlock()
	require.NoError(t, bypass.Sync(ctx, id))
	view, err := bypass.View(ctx, id)
	require.NoError(t, err)
	require.Zero(t, view.RemainingBytes)
	panel.mu.Lock()
	require.False(t, panel.state.Active)
	panel.mu.Unlock()
	user, err = repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, user.IsActive)
	require.True(t, user.ExpireAt.Time.After(time.Now()))
	require.NoError(t, repo.FinishInitialBenefit(ctx, id))
	require.NoError(t, onboarding.Accept(ctx, id, settings.LegalVersion(), "web"))
	require.NoError(t, benefits.GrantInitialBenefit(ctx, id))
	account, err = repo.Bypass.Account(ctx, id, false)
	require.NoError(t, err)
	require.EqualValues(t, 5e9, account.PurchasedBytes)
	require.EqualValues(t, 5e9, account.UsedBytes)
	// Linking moves the balance and permanent marker, so another channel cannot replenish it.
	primary := uuid.New()
	_, err = db.Exec(`INSERT INTO users(id)VALUES($1)`, primary)
	require.NoError(t, err)
	require.NoError(t, repo.WithTx(ctx, func(tx *repository.Repository) error { return tx.User.MergeAccounts(ctx, primary, id) }))
	account, err = repo.Bypass.Account(ctx, primary, false)
	require.NoError(t, err)
	require.EqualValues(t, 5e9, account.UsedBytes)
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM trial_bypass_grants WHERE user_id=$1`, primary).Scan(&count))
	require.Equal(t, 1, count)
	_, err = repo.GrantInitialTrialBypass(ctx, primary, 5e9)
	require.NoError(t, err)
	account, err = repo.Bypass.Account(ctx, primary, false)
	require.NoError(t, err)
	require.EqualValues(t, 5e9, account.PurchasedBytes)
}

func TestTrialBypassRejectsIneligibleAccountsAndMissingConfiguration(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	ctx := context.Background()
	var configuration *repository.TrialConfigurationError
	require.ErrorAs(t, repo.ValidateTrialBypass(ctx, 5e9), &configuration)
	require.NoError(t, repo.ValidateTrialBypass(ctx, 0))
	require.NoError(t, repo.Bypass.SaveConfig(ctx, repository.BypassConfig{Enabled: true, SquadIDs: []uuid.UUID{uuid.New()}}))
	for _, mode := range []string{"not-activated", "paid", "expired", "blocked"} {
		t.Run(mode, func(t *testing.T) {
			id := uuid.New()
			_, err := db.Exec(`INSERT INTO users(id,expire_at)VALUES($1,NOW()+INTERVAL '1 day')`, id)
			require.NoError(t, err)
			if mode != "not-activated" {
				_, err = repo.Benefit.Grant(ctx, id, "initial_trial", "test", 3)
				require.NoError(t, err)
			}
			if mode == "paid" {
				_, err = db.Exec(`UPDATE users SET tariff_id='00000000-0000-0000-0000-000000000001' WHERE id=$1`, id)
				require.NoError(t, err)
			}
			if mode == "expired" {
				_, err = db.Exec(`UPDATE users SET expire_at=NOW()-INTERVAL '1 second' WHERE id=$1`, id)
				require.NoError(t, err)
			}
			if mode == "blocked" {
				_, err = db.Exec(`UPDATE users SET access_state='disabled',disabled_reason='fixture' WHERE id=$1`, id)
				require.NoError(t, err)
			}
			granted, err := repo.GrantInitialTrialBypass(ctx, id, 5e9)
			require.NoError(t, err)
			require.False(t, granted)
			_, err = repo.Bypass.Account(ctx, id, false)
			require.ErrorIs(t, err, sql.ErrNoRows)
		})
	}
}
