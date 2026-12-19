package service

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"sync"
	"testing"
	"time"
)

func TestOnboardingConsentAndTrialLifecycle(t *testing.T) {
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	cfg := &config.Config{TrialDays: 3}
	onboarding := NewOnboardingService(repo, cfg)
	vpn := &integrationVPN{}
	benefit := NewBenefitService(cfg, repo, vpn, nil)
	newUser := func() uuid.UUID {
		id := uuid.New()
		_, err := db.Exec(`INSERT INTO users(id,devices_count)VALUES($1,0)`, id)
		require.NoError(t, err)
		return id
	}
	id := newUser()
	require.ErrorIs(t, onboarding.Accept(ctx, id, "anything", "web"), ErrDocumentsUnavailable)
	require.NoError(t, repo.Settings.SetMultiple(ctx, map[string]string{"terms_url": "https://example.test/terms", "privacy_url": "https://example.test/privacy", "legal_revision": "1", "trial_enabled": "true", "trial_days": "2", "trial_devices": "2"}))
	settings, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	require.ErrorIs(t, onboarding.Accept(ctx, id, "stale", "miniapp"), ErrLegalVersionChanged)
	errs := make(chan error, 20)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- onboarding.Accept(ctx, id, settings.LegalVersion(), "miniapp") }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM user_legal_acceptances WHERE user_id=$1`, id).Scan(&n))
	require.Equal(t, 1, n)
	pending, err := repo.InitialTrialState(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "pending", pending.Status)
	require.Equal(t, 2, pending.Days)
	require.Equal(t, 2, pending.Devices)
	u, err := repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.False(t, u.ExpireAt.Valid, "acceptance queues a trial, never grants access inline")
	vpn.offline.Store(true)
	require.Error(t, benefit.GrantInitialBenefit(ctx, id))
	require.NoError(t, repo.FailInitialBenefit(ctx, id, "Панель недоступна", "activation"))
	u, err = repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.False(t, u.ExpireAt.Valid)
	pending, err = repo.InitialTrialState(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "retrying", pending.Status)
	vpn.offline.Store(false)
	activatedAt := time.Now()
	require.NoError(t, benefit.GrantInitialBenefit(ctx, id))
	u, err = repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, 2, u.DevicesCount)
	require.WithinDuration(t, activatedAt.Add(48*time.Hour), u.ExpireAt.Time, 3*time.Second)
	expiry := u.ExpireAt.Time
	require.NoError(t, benefit.GrantInitialBenefit(ctx, id))
	u, err = repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, expiry.Equal(u.ExpireAt.Time))
	require.NoError(t, repo.FinishInitialBenefit(ctx, id))
	require.NoError(t, repo.Settings.Set(ctx, "legal_revision", "2"))
	updated, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	require.NotEqual(t, settings.LegalVersion(), updated.LegalVersion())
	accepted, err := repo.HasLegalAcceptance(ctx, id, updated.LegalVersion())
	require.NoError(t, err)
	require.False(t, accepted)
	require.NoError(t, onboarding.Accept(ctx, id, updated.LegalVersion(), "bot"))
	pending, err = repo.InitialTrialState(ctx, id)
	require.NoError(t, err)
	require.Empty(t, pending.Status)
	history, err := repo.LegalHistory(ctx, id)
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.Equal(t, "bot", history[0].Source)
	// Disabling only affects unissued trials; existing access remains untouched.
	waiting := newUser()
	require.NoError(t, onboarding.Accept(ctx, waiting, updated.LegalVersion(), "web"))
	require.NoError(t, repo.Settings.Set(ctx, "trial_enabled", "false"))
	require.NoError(t, benefit.GrantInitialBenefit(ctx, waiting))
	pending, err = repo.InitialTrialState(ctx, waiting)
	require.NoError(t, err)
	require.Empty(t, pending.Status)
	disabled := newUser()
	require.NoError(t, onboarding.Accept(ctx, disabled, updated.LegalVersion(), "web"))
	pending, err = repo.InitialTrialState(ctx, disabled)
	require.NoError(t, err)
	require.Empty(t, pending.Status)
	require.NoError(t, repo.Settings.Set(ctx, "trial_enabled", "true"))
	require.NoError(t, onboarding.Accept(ctx, disabled, updated.LegalVersion(), "web"))
	pending, err = repo.InitialTrialState(ctx, disabled)
	require.NoError(t, err)
	require.Empty(t, pending.Status, "enabling later must not backfill existing accounts")
	u, err = repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, expiry.Equal(u.ExpireAt.Time))
	// Account linking preserves acceptance and the single trial entitlement.
	primary, secondary := newUser(), newUser()
	require.NoError(t, onboarding.Accept(ctx, secondary, updated.LegalVersion(), "bot"))
	require.NoError(t, repo.WithTx(ctx, func(tx *repository.Repository) error { return tx.User.MergeAccounts(ctx, primary, secondary) }))
	accepted, err = repo.HasLegalAcceptance(ctx, primary, updated.LegalVersion())
	require.NoError(t, err)
	require.True(t, accepted)
	require.NoError(t, benefit.GrantInitialBenefit(ctx, primary))
	require.NoError(t, repo.FinishInitialBenefit(ctx, primary))
	require.NoError(t, onboarding.Accept(ctx, primary, updated.LegalVersion(), "web"))
	pending, err = repo.InitialTrialState(ctx, primary)
	require.NoError(t, err)
	require.Empty(t, pending.Status)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM user_benefits WHERE user_id=$1 AND benefit_type='initial_trial'`, primary).Scan(&n))
	require.Equal(t, 1, n)
	// A purchase while queued must keep its purchased expiry and device limit.
	paid := newUser()
	require.NoError(t, onboarding.Accept(ctx, paid, updated.LegalVersion(), "web"))
	paidUntil := time.Now().Add(30 * 24 * time.Hour)
	_, err = db.Exec(`UPDATE users SET tariff_id=(SELECT id FROM tariffs LIMIT 1),expire_at=$2,devices_count=5 WHERE id=$1`, paid, paidUntil)
	require.NoError(t, err)
	require.NoError(t, benefit.GrantInitialBenefit(ctx, paid))
	u, err = repo.User.GetByID(ctx, paid)
	require.NoError(t, err)
	require.Equal(t, 5, u.DevicesCount)
	require.WithinDuration(t, paidUntil, u.ExpireAt.Time, time.Millisecond)
}

type cancelledTrialVPN struct {
	integrationVPN
	cancel context.CancelFunc
}

func (v *cancelledTrialVPN) SyncSubscription(context.Context, uuid.UUID) error {
	v.cancel()
	return context.Canceled
}
func TestTrialRollbackSurvivesCancelledActivation(t *testing.T) {
	db := bypassTestDB(t)
	repo := repository.New(db)
	cfg := &config.Config{TrialDays: 3}
	ctx := context.Background()
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,devices_count)VALUES($1,0)`, id)
	require.NoError(t, err)
	st, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	require.NoError(t, repo.RecordLegalAcceptance(ctx, id, st.LegalVersion(), "web", map[string]string{}, 3, 3, 0))
	activationCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	svc := NewBenefitService(cfg, repo, &cancelledTrialVPN{cancel: cancel}, nil)
	require.Error(t, svc.GrantInitialBenefit(activationCtx, id))
	require.ErrorIs(t, activationCtx.Err(), context.Canceled)
	user, err := repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.False(t, user.ExpireAt.Valid)
	require.Zero(t, user.DevicesCount)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM user_benefits WHERE user_id=$1`, id).Scan(&n))
	require.Zero(t, n)
}
