package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"math"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/service"
	"sync"
	"testing"
	"time"
)

func trialBudgetNumber(value int64) *int64 { return &value }

type trialBudgetFixture struct {
	db    *sql.DB
	r     *BenefitRuntime
	now   *time.Time
	cfg   TrialBudgetConfiguration
	legal string
}

func newTrialBudgetFixture(t *testing.T) trialBudgetFixture {
	t.Helper()
	db, _, _, now, a, _, authority, terms := runtimeFixture(t)
	archive, err := NewLegalArchive(t.Context(), db, func() time.Time { return *now }, &legalFixtureAuthority{})
	require.NoError(t, err)
	published, err := archive.Publish(salesOwner(*now), LegalPublishCommand{id(21000), "synthetic_budget_documents", 0}, legalFixtureBundle())
	require.NoError(t, err)
	runtime, err := NewLegalBenefitRuntime(t.Context(), a, authority, "fixture-benefit-worker", time.Second)
	require.NoError(t, err)
	policy, err := catalog.NewPolicy(terms.Policy)
	require.NoError(t, err)
	return trialBudgetFixture{db, runtime, now, TrialBudgetConfiguration{Enabled: true, ApprovalRef: "synthetic-only-no-real-budget", PolicyHash: policy.Hash(), TrialDays: terms.TrialDays, LossPerGrantMinor: trialBudgetNumber(7), DailyLossLimitMinor: trialBudgetNumber(14), DailyIssuanceLimit: trialBudgetNumber(2)}, published.Version}
}
func (f trialBudgetFixture) configure(t *testing.T, expected int64) {
	t.Helper()
	require.NoError(t, f.r.ConfigureTrialBudget(salesOwner(*f.now), uuid.NewString(), "synthetic_budget", expected, f.cfg))
}
func (f trialBudgetFixture) accept(t *testing.T, owner string) {
	t.Helper()
	require.NoError(t, f.r.Accept(promoOwner(owner), uuid.MustParse(owner), f.legal, "web"))
}
func (f trialBudgetFixture) grant(owner string) error {
	return f.r.Benefits().GrantInitialBenefit(runtimeWorker(owner), uuid.MustParse(owner))
}
func (f trialBudgetFixture) counts(t *testing.T) (int64, int64, int64) {
	t.Helper()
	var count, loss, rights int64
	require.NoError(t, f.db.QueryRow(`SELECT (SELECT count(*) FROM trial_budget_reservations),(SELECT COALESCE(sum(loss_reserved_minor),0) FROM trial_budget_days),(SELECT count(*) FROM access_periods WHERE source_kind='trial')`).Scan(&count, &loss, &rights))
	return count, loss, rights
}

func TestTrialBudgetSQLMissingPolicyClosesGrantButConsentAndSupportProfileRemainIndependent(t *testing.T) {
	f := newTrialBudgetFixture(t)
	f.accept(t, userA)
	require.ErrorIs(t, f.grant(userA), ErrTrialBudgetUnavailable)
	_, err := f.r.ReadTrialBudget(t.Context())
	require.ErrorIs(t, err, ErrTrialBudgetUnavailable)
	count, loss, rights := f.counts(t)
	require.Zero(t, count)
	require.Zero(t, loss)
	require.Zero(t, rights)
	var accepted int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM benefit_consents`).Scan(&accepted))
	require.Equal(t, 1, accepted)
	require.NoError(t, f.r.Accept(promoOwner(userB), uuid.MustParse(userB), f.legal, "bot"), "budget must not block consent/registration")
}
func TestTrialBudgetSQLConcurrentAccountsNeverExceedLossOrIssuanceAndReplayAcrossChannels(t *testing.T) {
	for _, zeroCost := range []bool{false, true} {
		t.Run(map[bool]string{false: "money_boundary", true: "zero_cost_explicit_issuance_cap"}[zeroCost], func(t *testing.T) {
			f := newTrialBudgetFixture(t)
			if zeroCost {
				f.cfg.LossPerGrantMinor = trialBudgetNumber(0)
				f.cfg.DailyLossLimitMinor = trialBudgetNumber(0)
			}
			f.configure(t, 0)
			owners := []string{userA, userB}
			for i := 0; i < 6; i++ {
				owner := uuid.NewString()
				exec(t, f.db, `INSERT INTO users(id,telegram_id,access_state,revision) VALUES($1,$2,'enabled',1)`, owner, 10000+i)
				owners = append(owners, owner)
			}
			for _, owner := range owners {
				f.accept(t, owner)
			}
			var wg sync.WaitGroup
			results := make(chan error, len(owners))
			start := make(chan struct{})
			for _, owner := range owners {
				wg.Add(1)
				go func(owner string) { defer wg.Done(); <-start; results <- f.grant(owner) }(owner)
			}
			close(start)
			wg.Wait()
			close(results)
			succeeded := 0
			for err := range results {
				if err == nil {
					succeeded++
				} else {
					require.ErrorIs(t, err, ErrTrialBudgetExhausted)
				}
			}
			require.Equal(t, 2, succeeded)
			count, loss, rights := f.counts(t)
			require.EqualValues(t, 2, count)
			require.EqualValues(t, 2*(*f.cfg.LossPerGrantMinor), loss)
			require.EqualValues(t, 2, rights)
			var granted string
			require.NoError(t, f.db.QueryRow(`SELECT user_id::text FROM trial_budget_reservations ORDER BY user_id LIMIT 1`).Scan(&granted))
			for _, ctx := range []context.Context{promoOwner(granted), actor.WithContext(context.Background(), actor.Principal{Kind: actor.User, Channel: actor.Telegram, ID: granted}), runtimeWorker(granted)} {
				require.NoError(t, f.r.Benefits().GrantInitialBenefit(ctx, uuid.MustParse(granted)))
			}
			nextCount, nextLoss, nextRights := f.counts(t)
			require.Equal(t, count, nextCount)
			require.Equal(t, loss, nextLoss)
			require.Equal(t, rights, nextRights)
			var seats, gb, money int
			require.NoError(t, f.db.QueryRow(`SELECT (SELECT max(base_devices+paid_devices) FROM access_periods WHERE source_kind='trial'),(SELECT count(*) FROM bypass_grants),(SELECT count(*) FROM financial_events)`).Scan(&seats, &gb, &money))
			require.Equal(t, 3, seats)
			require.Zero(t, gb)
			require.Zero(t, money)
		})
	}
}
func TestTrialBudgetSQLMidnightUsesSingleAllocatorClockAndNoReconfigureReset(t *testing.T) {
	f := newTrialBudgetFixture(t)
	f.cfg.DailyIssuanceLimit = trialBudgetNumber(1)
	f.cfg.DailyLossLimitMinor = trialBudgetNumber(7)
	f.configure(t, 0)
	f.accept(t, userA)
	f.accept(t, userB)
	require.NoError(t, f.grant(userA))
	require.ErrorIs(t, f.grant(userB), ErrTrialBudgetExhausted)
	// New revision never resets the same day's committed counters.
	f.configure(t, 1)
	require.ErrorIs(t, f.grant(userB), ErrTrialBudgetExhausted)
	oldDay := f.now.UTC().Format("2006-01-02")
	*f.now = f.now.Add(time.Second)
	require.NotEqual(t, oldDay, f.now.UTC().Format("2006-01-02"))
	require.NoError(t, f.grant(userB))
	require.NoError(t, f.grant(userA), "next-day replay remains charged to the original day")
	var days int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM trial_budget_days WHERE grants=1 AND loss_reserved_minor=7`).Scan(&days))
	require.Equal(t, 2, days)
	// Aggregate observation reads the current day without moving old reservations.
	view, err := f.r.ReadTrialBudget(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 1, view.Grants)
	require.EqualValues(t, 7, view.ReservedLossMinor)
	reject(t, f.db, `UPDATE trial_budget_days SET grants=0,loss_reserved_minor=0`)
}
func TestTrialBudgetSQLRollbackAfterReservationAndDeferredSourceCounterGuards(t *testing.T) {
	f := newTrialBudgetFixture(t)
	f.configure(t, 0)
	f.accept(t, userA)
	exec(t, f.db, `CREATE FUNCTION fixture_trial_period_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.source_kind='trial' THEN RAISE EXCEPTION 'synthetic_period_fault'; END IF; RETURN NEW; END $$; CREATE TRIGGER fixture_trial_period_failure BEFORE INSERT ON access_periods FOR EACH ROW EXECUTE FUNCTION fixture_trial_period_failure()`)
	require.Error(t, f.grant(userA))
	count, loss, rights := f.counts(t)
	require.Zero(t, count)
	require.Zero(t, loss)
	require.Zero(t, rights)
	exec(t, f.db, `DROP TRIGGER fixture_trial_period_failure ON access_periods`)
	require.NoError(t, f.grant(userA))
	reject(t, f.db, `UPDATE trial_budget_days SET loss_reserved_minor=loss_reserved_minor+1`)
	reject(t, f.db, `DELETE FROM trial_budget_reservations`)
	reject(t, f.db, `UPDATE trial_budget_reservations SET loss_minor=0`)
	reject(t, f.db, `INSERT INTO trial_budget_days VALUES('2030-01-01',1,1)`)
}
func TestTrialBudgetSQLBanUnverifiedIdentityConsentAndUnapprovedTermsCannotConsumeBudget(t *testing.T) {
	f := newTrialBudgetFixture(t)
	f.configure(t, 0)
	f.accept(t, userA)
	exec(t, f.db, `UPDATE users SET access_state='banned',disabled_reason='synthetic',revision=revision+1 WHERE id=$1`, userA)
	require.Error(t, f.grant(userA))
	exec(t, f.db, `UPDATE users SET access_state='enabled',disabled_reason=NULL,verified_email=NULL,revision=revision+1 WHERE id=$1`, userA)
	require.ErrorIs(t, f.grant(userA), ErrTrialBudgetUnavailable)
	require.Error(t, f.grant(userB), "no consent")
	count, loss, rights := f.counts(t)
	require.Zero(t, count)
	require.Zero(t, loss)
	require.Zero(t, rights)
	f.cfg.Enabled = false
	f.configure(t, 1)
	f.accept(t, userB)
	require.ErrorIs(t, f.grant(userB), ErrTrialBudgetUnavailable)
	f.cfg.TrialDays = 4
	require.ErrorIs(t, f.r.ConfigureTrialBudget(salesOwner(*f.now), uuid.NewString(), "synthetic_wrong_terms", 2, f.cfg), ErrTrialBudgetUnavailable)
}
func TestTrialBudgetSQLMaxIntExactBoundaryAndExplicitOwnerCASAuditRollback(t *testing.T) {
	f := newTrialBudgetFixture(t)
	f.cfg.LossPerGrantMinor = trialBudgetNumber(math.MaxInt64)
	f.cfg.DailyLossLimitMinor = trialBudgetNumber(math.MaxInt64)
	f.cfg.DailyIssuanceLimit = trialBudgetNumber(math.MaxInt64)
	f.configure(t, 0)
	f.accept(t, userA)
	f.accept(t, userB)
	require.NoError(t, f.grant(userA))
	require.ErrorIs(t, f.grant(userB), ErrTrialBudgetExhausted)
	count, loss, rights := f.counts(t)
	require.EqualValues(t, 1, count)
	require.EqualValues(t, math.MaxInt64, loss)
	require.EqualValues(t, 1, rights)
	require.ErrorIs(t, f.r.ConfigureTrialBudget(salesOwner(*f.now), uuid.NewString(), "synthetic_overflow", math.MaxInt64, f.cfg), ErrTrialBudgetUnavailable)
	require.ErrorIs(t, f.r.ConfigureTrialBudget(salesOwner(*f.now), uuid.NewString(), "synthetic_stale", 0, f.cfg), ErrSalesRevision)
	exec(t, f.db, `CREATE FUNCTION fixture_trial_budget_audit_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='trial_budget_configured' THEN RAISE EXCEPTION 'synthetic_audit_fault'; END IF; RETURN NEW; END $$; CREATE TRIGGER fixture_trial_budget_audit_failure BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fixture_trial_budget_audit_failure()`)
	require.Error(t, f.r.ConfigureTrialBudget(salesOwner(*f.now), uuid.NewString(), "synthetic_audit", 1, f.cfg))
	var revision int64
	require.NoError(t, f.db.QueryRow(`SELECT revision FROM trial_budget_policy`).Scan(&revision))
	require.EqualValues(t, 1, revision)
}
func TestTrialBudgetSQLCapturedTimeCannotSwitchDayInsideOneGrant(t *testing.T) {
	f := newTrialBudgetFixture(t)
	f.configure(t, 0)
	f.accept(t, userA)
	original := *f.now
	calls := 0
	f.r.a.now = func() time.Time {
		calls++
		if calls > 1 {
			return original.Add(time.Second)
		}
		return original
	}
	require.NoError(t, f.grant(userA))
	require.Equal(t, 1, calls, "budget uses the allocator's captured transaction time")
	var day, allocated string
	require.NoError(t, f.db.QueryRow(`SELECT r.utc_day::text,(p.allocated_at AT TIME ZONE 'UTC')::date::text FROM trial_budget_reservations r JOIN access_periods p ON p.source_kind=r.source_kind AND p.source_ref=r.source_ref`).Scan(&day, &allocated))
	require.Equal(t, original.UTC().Format("2006-01-02"), day)
	require.Equal(t, day, allocated)
}
func TestTrialBudgetSQLCandidateServiceAndWorkerUseSameBudgetGate(t *testing.T) {
	f := newTrialBudgetFixture(t)
	f.cfg.DailyIssuanceLimit = trialBudgetNumber(1)
	f.configure(t, 0)
	f.accept(t, userA)
	f.accept(t, userB)
	transport, err := service.NewR1BenefitService(f.r.Benefits())
	require.NoError(t, err)
	require.NoError(t, transport.GrantInitialBenefit(promoOwner(userA), uuid.MustParse(userA)))
	err = f.r.Run(t.Context(), 2)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrTrialBudgetExhausted))
	var state string
	require.NoError(t, f.db.QueryRow(`SELECT state FROM benefit_trials WHERE user_id=$1`, userB).Scan(&state))
	require.Equal(t, "pending", state)
	count, _, rights := f.counts(t)
	require.EqualValues(t, 1, count)
	require.EqualValues(t, 1, rights)
}

type trialBudgetWithoutApprovalPort struct{ base BenefitRuntimeAuthority }

func (a trialBudgetWithoutApprovalPort) AuthorizeBenefitConfiguration(ctx context.Context, tx *sql.Tx, p actor.Principal) error {
	return a.base.AuthorizeBenefitConfiguration(ctx, tx, p)
}
func (a trialBudgetWithoutApprovalPort) AuthorizeBenefitBudget(ctx context.Context, tx *sql.Tx, p actor.Principal, q BenefitRequest, policy catalog.ServerPolicy, days int64, replay bool) error {
	return a.base.AuthorizeBenefitBudget(ctx, tx, p, q, policy, days, replay)
}
func TestTrialBudgetSQLSeparateApprovalAuthorityAndCurrentPermissionRequired(t *testing.T) {
	f := newTrialBudgetFixture(t)
	original := f.r.authority
	f.r.authority = trialBudgetWithoutApprovalPort{original}
	require.ErrorIs(t, f.r.ConfigureTrialBudget(salesOwner(*f.now), uuid.NewString(), "synthetic_no_approval", 0, f.cfg), actor.ErrForbidden)
	f.accept(t, userA)
	require.ErrorIs(t, f.grant(userA), ErrTrialBudgetUnavailable)
	f.r.authority = original
	require.ErrorIs(t, f.r.ConfigureTrialBudget(promoOwner(userA), uuid.NewString(), "synthetic_not_owner", 0, f.cfg), actor.ErrForbidden)
	f.configure(t, 0)
	require.NoError(t, f.grant(userA))
	original.(*benefitRuntimeFixtureAuthority).deny.Store(true)
	require.Error(t, f.grant(userA), "replay still checks current source authority")
	count, loss, rights := f.counts(t)
	require.EqualValues(t, 1, count)
	require.EqualValues(t, 7, loss)
	require.EqualValues(t, 1, rights)
}

func TestTrialBudgetSQLUnknownInputsAreDistinctFromExplicitZero(t *testing.T) {
	f := newTrialBudgetFixture(t)
	for _, field := range []string{"cost", "loss", "issuance"} {
		missing := f.cfg
		switch field {
		case "cost":
			missing.LossPerGrantMinor = nil
		case "loss":
			missing.DailyLossLimitMinor = nil
		case "issuance":
			missing.DailyIssuanceLimit = nil
		}
		require.ErrorIs(t, f.r.ConfigureTrialBudget(salesOwner(*f.now), uuid.NewString(), "synthetic_unknown", 0, missing), ErrTrialBudgetUnavailable)
	}
	f.cfg.LossPerGrantMinor = trialBudgetNumber(0)
	f.cfg.DailyLossLimitMinor = trialBudgetNumber(0)
	f.cfg.DailyIssuanceLimit = trialBudgetNumber(0)
	f.configure(t, 0)
	f.accept(t, userA)
	require.ErrorIs(t, f.grant(userA), ErrTrialBudgetExhausted)
	count, loss, rights := f.counts(t)
	require.Zero(t, count)
	require.Zero(t, loss)
	require.Zero(t, rights)
}
