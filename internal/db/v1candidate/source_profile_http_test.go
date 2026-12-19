package v1candidate_test

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	r1http "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/r1profile"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"strings"
	"testing"
	"time"
)

func TestSourceProfileSQLOnboardingSchedulerOwnerPromoAndVPNShareAllocator(t *testing.T) {
	db, a, d, transitions, q, c, now, owner, governance, ownerAuthority, promoAuthority := v1candidate.SourceProfileAdapterFixture(t)
	cfg := r1profile.SourceConfig{Allocator: a, Drafts: d, Queue: q, Transitions: transitions, Authority: governance, OwnerAuthority: ownerAuthority, PromoAuthority: promoAuthority, WorkerID: "fixture-benefit-worker", Retry: time.Minute, PreviewTTL: time.Minute, PreviewCapacity: 8, Now: func() time.Time { return *now }, User: service.NewUserService(nil, nil, nil), Owner: &admin.Handler{}}
	wrong := cfg
	wrong.Authority = nil
	_, err := r1profile.NewSources(wrong)
	require.Error(t, err)
	otherAllocator, err := v1candidate.NewPeriodAllocator(context.Background(), db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	wrong = cfg
	wrong.Allocator = otherAllocator
	_, err = r1profile.NewSources(wrong)
	require.Error(t, err)
	_, err = r1profile.NewSources(cfg)
	require.Error(t, err) // no published documents, no serving profile
	archive, documents := v1candidate.SourceProfileLegalFixture(t, db, now)
	profile, err := r1profile.NewSources(cfg)
	require.NoError(t, err)
	policy := catalog.ServerPolicy{ID: "10000000-0000-0000-0000-000000000001", Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{"40000000-0000-4000-8000-000000000001"}}
	settings := v1candidate.BenefitConfiguration{LegalVersion: documents.Version, TrialEnabled: true, TrialDays: 3, Policy: policy}
	require.NoError(t, profile.Runtime.Configure(owner, "10000000-0000-0000-0000-000000018500", "fixture_configuration", 0, settings))
	v1candidate.SourceProfileTrialBudgetFixture(t, profile.Runtime, owner, policy, 3)
	var recorded bool
	require.NoError(t, db.QueryRow(`SELECT (safe_diff->'change'->'configuration'->>'TrialEnabled')::boolean FROM admin_audit WHERE action='benefit_configuration'`).Scan(&recorded))
	require.True(t, recorded)
	self := actor.WithContext(context.Background(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: c.OwnerID})
	require.NoError(t, profile.Onboarding.Accept(self, uuid.MustParse(c.OwnerID), documents.Version, "web"))
	_, err = db.Exec(`INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES('10000000-0000-0000-0000-000000018501',$1,'ordinary',1,'fixture/profile/1','current')`, c.OwnerID)
	require.NoError(t, err)
	// This is the same bounded startup tick used by the R1 scheduler. Native
	// driver deliberately unavailable: local grants must remain durable/pending.
	require.NoError(t, profile.Scheduler.RunR1Once(context.Background()))
	_, err = q.RunOnce(context.Background(), "10000000-0000-0000-0000-000000018501")
	require.ErrorIs(t, err, v1candidate.ErrVPNUnavailable)
	require.NoError(t, profile.VPN.SyncSubscription(self, uuid.MustParse(c.OwnerID)))
	require.Nil(t, profile.VPN.Client())
	var sources, applied, money int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT applied_generation FROM vpn_projection),(SELECT count(*) FROM financial_events)`).Scan(&sources, &applied, &money))
	require.Equal(t, 1, sources)
	require.Zero(t, applied)
	require.Zero(t, money)
	// Existing owner/user handlers now call the same allocator; no legacy repo,
	// SDK client, independent expiry setter or fallback exists in this profile.
	body := `{"command_id":"10000000-0000-0000-0000-000000018502","user_id":"` + c.OwnerID + `","days":2,"reason":"fixture_owner_gift","account_revision":1}`
	call := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/admin/add_days", strings.NewReader(body)).WithContext(owner)
		profile.Owner.HandleWebAdminAddDays(w, r)
		return w
	}
	w := call()
	require.Equal(t, 200, w.Code, w.Body.String())
	bundle, _, err := archive.Revision(context.Background(), documents.Version)
	require.NoError(t, err)
	original := bundle.Terms
	bundle.Terms += "\nSYNTHETIC revised fixture terms"
	nextDocs, err := archive.Publish(owner, v1candidate.LegalPublishCommand{ID: "10000000-0000-0000-0000-000000018503", Reason: "fixture_version", ExpectedRevision: 1}, bundle)
	require.NoError(t, err)
	mux := http.NewServeMux()
	require.NoError(t, r1http.RegisterLegalDocuments(mux, archive))
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("GET", documents.URLs["terms"], nil))
	require.Equal(t, 200, response.Code)
	require.Equal(t, original, response.Body.String())
	require.Contains(t, response.Header().Get("Cache-Control"), "immutable")
	require.Contains(t, response.Header().Get("Content-Type"), "text/plain")
	conditional := httptest.NewRequest("GET", documents.URLs["terms"], nil)
	conditional.Header.Set("If-None-Match", response.Header().Get("ETag"))
	cached := httptest.NewRecorder()
	mux.ServeHTTP(cached, conditional)
	require.Equal(t, 304, cached.Code)

	require.Equal(t, 409, call().Code) // current consent cannot be bypassed by owner source
	require.NoError(t, profile.Onboarding.Accept(self, uuid.MustParse(c.OwnerID), nextDocs.Version, "web"))
	require.Equal(t, 200, call().Code)
	raw, _ := json.Marshal(map[string]any{"day_policy": policy})
	_, err = db.Exec(`INSERT INTO promo_definitions(code,kind,reward,max_uses,only_new,terms) VALUES('PROFILE3','days',3,1,false,$1)`, string(raw))
	require.NoError(t, err)
	result, _, err := profile.User.ActivatePromo(self, uuid.MustParse(c.OwnerID), "profile3")
	require.NoError(t, err)
	require.Equal(t, 3, result.Value)
	require.NoError(t, profile.Automation.ProcessAutomations(context.Background()))
	require.NoError(t, profile.Scheduler.RunR1Once(context.Background()))
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events)`).Scan(&sources, &money))
	require.Equal(t, 3, sources)
	require.Zero(t, money)
	var names string
	require.NoError(t, db.QueryRow(`SELECT string_agg(source_kind,',' ORDER BY starts_at) FROM access_periods`).Scan(&names))
	require.Equal(t, "trial,operator,promo_days", names)
	// Refuse duplicate/mixed bindings before any background work starts.
	_, err = r1profile.NewSources(cfg)
	require.Error(t, err)
}

func TestSourceProfileSQLRecoveryAndNotificationsBoundToSameQueue(t *testing.T) {
	db, a, d, p, q, c, now, _, governance, ownerAuthority, promoAuthority := v1candidate.SourceProfileAdapterFixture(t)
	v1candidate.SourceProfileLegalFixture(t, db, now)
	quota, err := v1candidate.NewQuotaStore(context.Background(), a)
	require.NoError(t, err)
	outbox, err := v1candidate.NewExhaustionQueue(quota, "fixture-benefit-worker", time.Minute, time.Second, time.Minute)
	require.NoError(t, err)
	approved := 0
	recovery, err := v1candidate.NewRecoveryWorker(p, q, "fixture-recovery-worker", v1candidate.RecoveryPolicy{Batch: 10, MaxBatches: 1, Timeout: time.Second, AttemptTimeout: time.Second}, func(context.Context, string) error { approved++; return v1candidate.ErrVPNUnavailable })
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture:profile-recovery','current')`, "aaa00000-0000-4000-8000-000000000001", c.OwnerID)
	require.NoError(t, err)
	_, err = a.ReadTerms(context.Background(), c.OwnerID)
	require.NoError(t, err)
	dependencies := profileNoticeDependencies{}
	cfg := r1profile.SourceConfig{Allocator: a, Drafts: d, Queue: q, Transitions: p, Authority: governance, OwnerAuthority: ownerAuthority, PromoAuthority: promoAuthority, WorkerID: "fixture-benefit-worker", Retry: time.Minute, PreviewTTL: time.Minute, PreviewCapacity: 8, Now: func() time.Time { return *now }, User: service.NewUserService(nil, nil, nil), Owner: &admin.Handler{}, Recovery: recovery, Exhaustion: outbox, NotificationPreferences: dependencies, Notifier: dependencies, NotificationApproval: func(context.Context, uuid.UUID) error { return nil }, NotificationBatch: 1, NotificationTimeout: time.Second}
	profile, err := r1profile.NewSources(cfg)
	require.NoError(t, err)
	require.ErrorIs(t, profile.Scheduler.RunR1Once(context.Background()), v1candidate.ErrRecoveryPending)
	require.Positive(t, approved, "scheduler used admission-gated RecoveryWorker, not legacy Advance")
}

type profileNoticeDependencies struct{ notifier.Notifier }

func (profileNoticeDependencies) NotificationPreferences(context.Context, uuid.UUID) (repository.NotificationPreferences, error) {
	return repository.DefaultNotificationPreferences(), nil
}
