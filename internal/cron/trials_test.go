package cron

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/testutil"
)

type preparedTrialVPN struct {
	service.IVPNService
	calls chan uuid.UUID
}

func (v preparedTrialVPN) SyncSubscription(_ context.Context, id uuid.UUID) error {
	v.calls <- id
	return nil
}

func TestTrialWorkerWakesAfterCommitAndDrainsWithoutFiveSecondTick(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	ctx := context.Background()
	cfg := &config.Config{TrialDays: 3}
	require.NoError(t, repo.Settings.SetMultiple(ctx, map[string]string{"terms_url": "https://example.test/terms", "privacy_url": "https://example.test/privacy", "trial_enabled": "true", "trial_days": "3", "trial_devices": "2"}))
	settings, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	onboarding := service.NewOnboardingService(repo, cfg)
	invalid := uuid.New()
	_, err = db.Exec(`INSERT INTO users(id)VALUES($1)`, invalid)
	require.NoError(t, err)
	require.ErrorIs(t, onboarding.Accept(ctx, invalid, "outdated", "miniapp"), service.ErrLegalVersionChanged)
	select {
	case <-onboarding.TrialRequests():
		t.Fatal("failed consent must not wake activation")
	default:
	}
	// This request has no in-process notification: a restarted worker must still find it.
	persisted := uuid.New()
	_, err = db.Exec(`INSERT INTO users(id)VALUES($1)`, persisted)
	require.NoError(t, err)
	require.NoError(t, repo.RecordLegalAcceptance(ctx, persisted, settings.LegalVersion(), "web", map[string]string{}, 3, 2, 0))
	calls := make(chan uuid.UUID, 8)
	benefit := service.NewBenefitService(cfg, repo, preparedTrialVPN{calls: calls}, nil)
	scheduler := NewScheduler(cfg, repo, &service.Services{Onboarding: onboarding, Benefit: benefit}, nil, nil)
	done := make(chan struct{})
	go func() { defer close(done); scheduler.trialLoop() }()
	t.Cleanup(func() {
		scheduler.Stop()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("trial worker did not stop")
		}
	})
	await := func(id uuid.UUID) {
		t.Helper()
		select {
		case activated := <-calls:
			require.Equal(t, id, activated)
		case <-time.After(2 * time.Second):
			t.Fatal("trial waited for the periodic five-second tick")
		}
		require.Eventually(t, func() bool { pending, err := repo.HasPendingTrial(ctx, id); return err == nil && !pending }, time.Second, 10*time.Millisecond)
		user, err := repo.User.GetByID(ctx, id)
		require.NoError(t, err)
		require.True(t, user.ExpireAt.Valid)
		require.Equal(t, 2, user.DevicesCount)
	}
	await(persisted)
	for range 3 {
		id := uuid.New()
		_, err = db.Exec(`INSERT INTO users(id)VALUES($1)`, id)
		require.NoError(t, err)
		require.NoError(t, onboarding.Accept(ctx, id, settings.LegalVersion(), "miniapp"))
		await(id)
	}
	// Duplicate consent wakes an empty queue but never adds another trial.
	require.NoError(t, onboarding.Accept(ctx, persisted, settings.LegalVersion(), "bot"))
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM user_benefits WHERE benefit_type='initial_trial'`).Scan(&count))
	require.Equal(t, 4, count)
}
