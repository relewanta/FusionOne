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
	"testing"
	"time"
)

type benefitFixtureAuthority struct{ deny bool }

func (f *benefitFixtureAuthority) AuthorizeBenefit(_ context.Context, _ *sql.Tx, _ actor.Principal, r BenefitRequest, old *PeriodTerms) (ApprovedBenefit, error) {
	if f.deny {
		return ApprovedBenefit{}, errors.New("fixture_current_consent_or_budget_denied")
	}
	if old != nil {
		return ApprovedBenefit{old.Policy.Snapshot(), old.Period.Days}, nil
	}
	days := r.RequestedDays
	if r.Kind == "trial" {
		days = 3
	}
	return ApprovedBenefit{catalog.ServerPolicy{ID: id(1), Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{"40000000-0000-4000-8000-000000000001"}}, days}, nil
}
func benefitContext() context.Context {
	return actor.WithContext(context.Background(), actor.Principal{ID: "fixture-trial-worker", Kind: actor.Worker, Channel: actor.Job})
}
func TestBenefitsSQLServiceTrialReplayThenPaidPreservesSources(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	auth := &benefitFixtureAuthority{}
	b, err := NewBenefits(a, auth)
	require.NoError(t, err)
	svc, err := service.NewR1BenefitService(b)
	require.NoError(t, err)
	ctx := benefitContext()
	owner := uuid.MustParse(c.OwnerID)
	require.NoError(t, svc.GrantInitialBenefit(ctx, owner))
	// The service must use the explicit profile before touching nil legacy ports.
	require.NoError(t, svc.GrantBenefit(ctx, owner, "initial_trial", "untrusted", 999))
	var trialID string
	var start, end time.Time
	require.NoError(t, db.QueryRow(`SELECT id,starts_at,ends_at FROM access_periods WHERE source_kind='trial'`).Scan(&trialID, &start, &end))
	require.Equal(t, 72*time.Hour, end.Sub(start))
	c.Devices = 10
	paidPeriodSource(t, db, d, c, *now, 15001)
	paid, err := a.AllocatePaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.True(t, paid.Period.Start.Equal(end))
	require.EqualValues(t, 10, paid.Period.Devices)
	// Delivery failures are retried by the queue; there is no service remote call
	// or source rollback and another authenticated worker cannot issue a new trial.
	ctx2 := actor.WithContext(context.Background(), actor.Principal{ID: "fixture-restart-worker", Kind: actor.Worker, Channel: actor.Job})
	require.NoError(t, svc.GrantInitialBenefit(ctx2, owner))
	var sources, paidFacts int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events)`).Scan(&sources, &paidFacts))
	require.Equal(t, 2, sources)
	require.Equal(t, 1, paidFacts)
	var retained string
	require.NoError(t, db.QueryRow(`SELECT actor FROM access_periods WHERE id=$1`, trialID).Scan(&retained))
	require.Equal(t, "fixture-trial-worker", retained)
	auth.deny = true
	require.Error(t, svc.GrantInitialBenefit(ctx, owner))
}
func TestBenefitsSQLAutomationConcurrentOnceAfterPaidQueue(t *testing.T) {
	db, a, _, current, next, c, _, _ := ownerSourcesFixture(t)
	b, err := NewBenefits(a, &benefitFixtureAuthority{})
	require.NoError(t, err)
	svc, err := service.NewR1BenefitService(b)
	require.NoError(t, err)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- svc.GrantBenefit(benefitContext(), uuid.MustParse(c.OwnerID), "automation:17", "approved fixture", 3)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var devices, days, count int
	var start, end time.Time
	require.NoError(t, db.QueryRow(`SELECT base_devices,duration_days,starts_at,ends_at FROM access_periods WHERE source_kind='automation'`).Scan(&devices, &days, &start, &end))
	require.Equal(t, 3, devices)
	require.Equal(t, 3, days)
	require.True(t, start.Equal(next.Period.End))
	require.Equal(t, 72*time.Hour, end.Sub(start))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&count))
	require.Equal(t, 2, count)
	var unchanged time.Time
	require.NoError(t, db.QueryRow(`SELECT ends_at FROM access_periods WHERE id=$1`, current.ID).Scan(&unchanged))
	require.True(t, unchanged.Equal(current.Period.End))
	for _, kind := range []string{"gift", "automation:017", "automation:0", "automation:-1"} {
		require.ErrorIs(t, svc.GrantBenefit(benefitContext(), uuid.MustParse(c.OwnerID), kind, "fixture", 3), ErrBenefitSource)
	}
}
func TestBenefitsSQLQueueFailureRollsBackGrantThenRetry(t *testing.T) {
	db, _, c, _, a := periodFixture(t)
	b, err := NewBenefits(a, &benefitFixtureAuthority{})
	require.NoError(t, err)
	svc, err := service.NewR1BenefitService(b)
	require.NoError(t, err)
	exec(t, db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture/benefit/1','current')`, id(15099), c.OwnerID)
	exec(t, db, `CREATE FUNCTION fail_benefit_queue() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture queue fault'; END $$;CREATE TRIGGER fail_benefit_queue BEFORE INSERT OR UPDATE ON vpn_projection FOR EACH ROW EXECUTE FUNCTION fail_benefit_queue()`)
	require.Error(t, svc.GrantInitialBenefit(benefitContext(), uuid.MustParse(c.OwnerID)))
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&count))
	require.Zero(t, count)
	exec(t, db, `DROP TRIGGER fail_benefit_queue ON vpn_projection;DROP FUNCTION fail_benefit_queue()`)
	require.NoError(t, svc.GrantInitialBenefit(benefitContext(), uuid.MustParse(c.OwnerID)))
	closed, err := NewBenefits(a, nil)
	require.NoError(t, err)
	require.ErrorIs(t, closed.GrantInitialBenefit(benefitContext(), uuid.MustParse(c.OwnerID)), ErrBenefitSource)
	require.ErrorIs(t, b.GrantInitialBenefit(context.Background(), uuid.MustParse(c.OwnerID)), ErrBenefitSource)
	_, err = service.NewR1BenefitService(nil)
	require.Error(t, err)
}
