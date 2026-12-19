package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/service"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Budget/session edges are doubles; eligibility, pending, grant, execution and
// generation use real PostgreSQL transactions. No monetary budget is invented.
type benefitRuntimeFixtureAuthority struct{ deny atomic.Bool }

func (a *benefitRuntimeFixtureAuthority) AuthorizeBenefitConfiguration(_ context.Context, _ *sql.Tx, p actor.Principal) error {
	return p.Authorize(actor.Owner, "")
}
func (a *benefitRuntimeFixtureAuthority) AuthorizeBenefitBudget(_ context.Context, _ *sql.Tx, _ actor.Principal, _ BenefitRequest, _ catalog.ServerPolicy, _ int64, _ bool) error {
	if a.deny.Load() {
		return errors.New("fixture_budget_not_approved")
	}
	return nil
}
func (a *benefitRuntimeFixtureAuthority) AuthorizeTrialBudgetConfiguration(_ context.Context, _ *sql.Tx, p actor.Principal, _ TrialBudgetConfiguration) error {
	return p.Authorize(actor.Owner, "")
}

func runtimeFixture(t *testing.T) (*sql.DB, *DraftStore, DraftCommand, *time.Time, *PeriodAllocator, *BenefitRuntime, *benefitRuntimeFixtureAuthority, BenefitConfiguration) {
	t.Helper()
	db, d, c, now, a := periodFixture(t)
	auth := &benefitRuntimeFixtureAuthority{}
	r, err := NewBenefitRuntime(a, auth, "fixture-benefit-worker", time.Minute)
	require.NoError(t, err)
	cfg := BenefitConfiguration{LegalVersion: "legal-v1", TrialEnabled: true, TrialDays: 3, Policy: catalog.ServerPolicy{ID: id(1), Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{"40000000-0000-4000-8000-000000000001"}}}
	require.NoError(t, r.Configure(salesOwner(*now), id(18000), "fixture_config", 0, cfg))
	return db, d, c, now, a, r, auth, cfg
}
func runtimeWorker(owner string) context.Context {
	return actor.WithContext(context.Background(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "fixture-benefit-worker", AccountID: owner})
}
func runtimeAccept(t *testing.T, r *BenefitRuntime, owner string) {
	t.Helper()
	require.NoError(t, r.Accept(promoOwner(owner), uuid.MustParse(owner), "legal-v1", "web"))
}
func parallelRuntime(t *testing.T, r *BenefitRuntime) {
	t.Helper()
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- r.Run(context.Background(), 20) }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
}
func TestBenefitRuntimeSQLConsentTrialConcurrentRestartAndPaid(t *testing.T) {
	db, d, c, now, a, r, auth, cfg := runtimeFixture(t)
	onboarding, err := service.NewR1OnboardingService(r)
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, onboarding.Accept(promoOwner(c.OwnerID), uuid.MustParse(c.OwnerID), "legal-v1", "miniapp"))
	}
	parallelRuntime(t, r)
	var trials, sources, money int
	var state string
	var period string
	require.NoError(t, db.QueryRow(`SELECT state,period_id FROM benefit_trials WHERE user_id=$1`, c.OwnerID).Scan(&state, &period))
	require.Equal(t, "granted", state)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods WHERE source_kind='trial'`).Scan(&trials))
	require.Equal(t, 1, trials)
	var start, end time.Time
	var seats int64
	require.NoError(t, db.QueryRow(`SELECT starts_at,ends_at,base_devices+paid_devices FROM access_periods WHERE id=$1`, period).Scan(&start, &end, &seats))
	require.Equal(t, 72*time.Hour, end.Sub(start))
	require.EqualValues(t, 3, seats)
	c.Devices = 10
	paidPeriodSource(t, db, d, c, *now, 18001)
	paid, err := a.AllocatePaid(context.Background(), c.ID, c.OwnerID)
	require.NoError(t, err)
	require.True(t, paid.Period.Start.Equal(end))
	cfg.LegalVersion = "legal-v2"
	cfg.TrialDays = 30
	require.NoError(t, r.Configure(salesOwner(*now), id(18002), "fixture_reconsent", 1, cfg))
	require.ErrorIs(t, r.Benefits().GrantInitialBenefit(runtimeWorker(c.OwnerID), uuid.MustParse(c.OwnerID)), ErrBenefitIneligible)
	require.NoError(t, onboarding.Accept(promoOwner(c.OwnerID), uuid.MustParse(c.OwnerID), "legal-v2", "bot"))
	restarted, err := NewBenefitRuntime(a, auth, "fixture-benefit-worker", time.Minute)
	require.NoError(t, err)
	require.NoError(t, restarted.Benefits().GrantInitialBenefit(runtimeWorker(c.OwnerID), uuid.MustParse(c.OwnerID)))
	require.NoError(t, restarted.Run(context.Background(), 20))
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events)`).Scan(&sources, &money))
	require.Equal(t, 2, sources)
	require.Equal(t, 1, money)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM benefit_trials`).Scan(&trials))
	require.Equal(t, 1, trials)
	reject(t, db, `UPDATE benefit_trials SET days=30 WHERE user_id=$1`, c.OwnerID)
	reject(t, db, `DELETE FROM benefit_trials WHERE user_id=$1`, c.OwnerID)
}
func seedRuntimeAutomation(t *testing.T, r *BenefitRuntime, owner string, now *time.Time) {
	t.Helper()
	runtimeAccept(t, r, owner)
	require.NoError(t, r.Run(context.Background(), 20))
	*now = now.Add(5 * 24 * time.Hour)
	require.NoError(t, r.SetMarketing(promoOwner(owner), uuid.MustParse(owner), true))
	require.NoError(t, r.ConfigureRule(salesOwner(*now), id(18100), "fixture_rule", BenefitRule{ID: 17, Name: "fixture", InactivityDays: 1, Days: 3, DailyLimitDays: 100, AccountLimitDays: 30, Active: true, Notification: "fixture_notification"}))
	require.NoError(t, r.QueueAutomation(runtimeWorker(owner), owner, 17))
}
func TestBenefitRuntimeSQLAutomationPendingPaidTenQueuedTenBonusThree(t *testing.T) {
	db, d, c, now, a, r, _, _ := runtimeFixture(t)
	seedRuntimeAutomation(t, r, c.OwnerID, now)
	c.Devices = 10
	paidPeriodSource(t, db, d, c, *now, 18101)
	current, err := a.AllocatePaid(context.Background(), c.ID, c.OwnerID)
	require.NoError(t, err)
	_, err = a.ConfirmActivation(context.Background(), boundary(current, *now))
	require.NoError(t, err)
	c.ID = id(18102)
	paidPeriodSource(t, db, d, c, *now, 18103)
	next, err := a.AllocatePaid(context.Background(), c.ID, c.OwnerID)
	require.NoError(t, err)
	parallelRuntime(t, r)
	var start, end time.Time
	var seats, sources, executions, notifications, pending, gb, addons int
	require.NoError(t, db.QueryRow(`SELECT starts_at,ends_at,base_devices+paid_devices FROM access_periods WHERE source_kind='automation'`).Scan(&start, &end, &seats))
	require.Equal(t, 3, seats)
	require.True(t, start.Equal(next.Period.End))
	require.Equal(t, 72*time.Hour, end.Sub(start))
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM benefit_executions),(SELECT count(*) FROM benefit_notifications),(SELECT count(*) FROM benefit_automation_pending),(SELECT count(*) FROM bypass_grants),(SELECT count(*) FROM device_extensions)`).Scan(&sources, &executions, &notifications, &pending, &gb, &addons))
	require.Equal(t, 4, sources)
	require.Equal(t, 1, executions)
	require.Equal(t, 1, notifications)
	require.Zero(t, pending)
	require.Zero(t, gb)
	require.Zero(t, addons)
	// Rule edits cannot send a new notification or grant again on an old source.
	require.NoError(t, r.ConfigureRule(salesOwner(*now), id(18104), "fixture_rule_edit", BenefitRule{ID: 17, ExpectedRevision: 1, Name: "fixture", InactivityDays: 1, Days: 30, DailyLimitDays: 100, AccountLimitDays: 30, Active: true, Notification: "changed_fixture"}))
	require.NoError(t, r.Benefits().GrantBenefit(runtimeWorker(c.OwnerID), uuid.MustParse(c.OwnerID), "automation:17", "fixture", 30))
	var body string
	require.NoError(t, db.QueryRow(`SELECT body FROM benefit_notifications`).Scan(&body))
	require.Equal(t, "fixture_notification", body)
	var retained time.Time
	require.NoError(t, db.QueryRow(`SELECT ends_at FROM access_periods WHERE id=$1`, current.ID).Scan(&retained))
	require.True(t, retained.Equal(current.Period.End))
	reject(t, db, `DELETE FROM benefit_executions`)
}
func TestBenefitRuntimeSQLEligibilityBudgetConsentBanAndMarketing(t *testing.T) {
	db, _, c, now, _, r, auth, cfg := runtimeFixture(t)
	runtimeAccept(t, r, c.OwnerID)
	auth.deny.Store(true)
	require.Error(t, r.Run(context.Background(), 20))
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&count))
	require.Zero(t, count)
	auth.deny.Store(false)
	require.NoError(t, r.Run(context.Background(), 20))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&count))
	require.Zero(t, count) // backoff
	*now = now.Add(time.Minute)
	exec(t, db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, c.OwnerID)
	require.Error(t, r.Benefits().GrantInitialBenefit(runtimeWorker(c.OwnerID), uuid.MustParse(c.OwnerID)))
	exec(t, db, `UPDATE users SET access_state='enabled',disabled_reason=NULL,revision=revision+1 WHERE id=$1`, c.OwnerID)
	cfg.LegalVersion = "legal-v2"
	require.NoError(t, r.Configure(salesOwner(*now), id(18200), "fixture_legal", 1, cfg))
	require.ErrorIs(t, r.Benefits().GrantInitialBenefit(runtimeWorker(c.OwnerID), uuid.MustParse(c.OwnerID)), ErrBenefitIneligible)
	require.NoError(t, r.Accept(promoOwner(c.OwnerID), uuid.MustParse(c.OwnerID), "legal-v2", "web"))
	wrong := actor.WithContext(context.Background(), actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "untrusted-worker", AccountID: c.OwnerID})
	require.ErrorIs(t, r.Benefits().GrantInitialBenefit(wrong, uuid.MustParse(c.OwnerID)), actor.ErrForbidden)
	require.NoError(t, r.Run(context.Background(), 20))
	*now = now.Add(5 * 24 * time.Hour)
	require.NoError(t, r.ConfigureRule(salesOwner(*now), id(18201), "fixture_rule", BenefitRule{ID: 17, Name: "fixture", InactivityDays: 1, Days: 3, DailyLimitDays: 100, AccountLimitDays: 30, Active: true}))
	require.ErrorIs(t, r.QueueAutomation(runtimeWorker(c.OwnerID), c.OwnerID, 17), ErrBenefitIneligible) // legal acceptance is not marketing
	require.NoError(t, r.SetMarketing(promoOwner(c.OwnerID), uuid.MustParse(c.OwnerID), true))
	require.NoError(t, r.QueueAutomation(runtimeWorker(c.OwnerID), c.OwnerID, 17))
	require.NoError(t, r.SetMarketing(promoOwner(c.OwnerID), uuid.MustParse(c.OwnerID), false))
	require.ErrorIs(t, r.Benefits().GrantBenefit(runtimeWorker(c.OwnerID), uuid.MustParse(c.OwnerID), "automation:17", "fixture", 3), ErrBenefitIneligible)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM benefit_executions`).Scan(&count))
	require.Zero(t, count)
}
func TestBenefitRuntimeSQLExecutionNotificationGenerationRollbackAndRetry(t *testing.T) {
	db, _, c, now, a, r, auth, _ := runtimeFixture(t)
	seedRuntimeAutomation(t, r, c.OwnerID, now)
	exec(t, db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture/runtime/1','current')`, id(18300), c.OwnerID)
	_, err := a.ReadTerms(context.Background(), c.OwnerID)
	require.NoError(t, err)
	var before int64
	require.NoError(t, db.QueryRow(`SELECT desired_generation FROM vpn_projection WHERE identity_id=$1`, id(18300)).Scan(&before))
	exec(t, db, `CREATE FUNCTION fail_runtime_notification() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture notification fault'; END $$;CREATE TRIGGER fail_runtime_notification BEFORE INSERT ON benefit_notifications FOR EACH ROW EXECUTE FUNCTION fail_runtime_notification()`)
	require.Error(t, r.Run(context.Background(), 20))
	var sources, executions, pending int
	var after int64
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM benefit_executions),(SELECT count(*) FROM benefit_automation_pending)`).Scan(&sources, &executions, &pending))
	require.Equal(t, 1, sources)
	require.Zero(t, executions)
	require.Equal(t, 1, pending)
	require.NoError(t, db.QueryRow(`SELECT desired_generation FROM vpn_projection WHERE identity_id=$1`, id(18300)).Scan(&after))
	require.Equal(t, before, after)
	exec(t, db, `DROP TRIGGER fail_runtime_notification ON benefit_notifications;DROP FUNCTION fail_runtime_notification()`)
	*now = now.Add(time.Minute)
	restarted, err := NewBenefitRuntime(a, auth, "fixture-benefit-worker", time.Minute)
	require.NoError(t, err)
	require.NoError(t, restarted.Run(context.Background(), 20))
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM benefit_executions),(SELECT count(*) FROM benefit_automation_pending)`).Scan(&sources, &executions, &pending))
	require.Equal(t, 2, sources)
	require.Equal(t, 1, executions)
	require.Zero(t, pending)
}
func TestBenefitRuntimeSQLDisabledTrialAndExistingPaidNeverGainInitialTrial(t *testing.T) {
	db, d, c, now, _, r, _, cfg := runtimeFixture(t)
	runtimeAccept(t, r, c.OwnerID)
	cfg.TrialEnabled = false
	require.NoError(t, r.Configure(salesOwner(*now), id(18400), "fixture_disable", 1, cfg))
	cfg.TrialEnabled = true
	require.NoError(t, r.Configure(salesOwner(*now), id(18401), "fixture_enable", 2, cfg))
	runtimeAccept(t, r, c.OwnerID)
	require.NoError(t, r.Run(context.Background(), 20))
	c.OwnerID = userB
	c.ID = id(18402)
	paidPeriodSource(t, db, d, c, *now, 18403)
	runtimeAccept(t, r, userB)
	require.NoError(t, r.Run(context.Background(), 20))
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM benefit_trials WHERE state='cancelled'`).Scan(&count))
	require.Equal(t, 2, count)
	// A payment arriving AFTER consent but BEFORE trial execution also consumes
	// no trial. Cancel its pending marker without a perpetual error/retry loop.
	third := id(18404)
	exec(t, db, `INSERT INTO users(id,verified_email,access_state,revision) VALUES($1,'third@example.test','enabled',1)`, third)
	runtimeAccept(t, r, third)
	c.OwnerID = third
	c.ID = id(18405)
	paidPeriodSource(t, db, d, c, *now, 18406)
	require.NoError(t, r.Run(context.Background(), 20))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM benefit_trials WHERE state='cancelled'`).Scan(&count))
	require.Equal(t, 3, count)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&count))
	require.Zero(t, count)
	_, err := NewBenefitRuntime(r.a, nil, "fixture", time.Minute)
	require.Error(t, err)
}
