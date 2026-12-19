package r1profile

import (
	"context"
	"database/sql"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/testutil"
)

type sourceProfileInitialAuthority struct{}

func (sourceProfileInitialAuthority) AuthorizeBenefitConfiguration(_ context.Context, _ *sql.Tx, p actor.Principal) error {
	return p.Authorize(actor.Owner, "")
}
func (sourceProfileInitialAuthority) AuthorizeBenefitBudget(context.Context, *sql.Tx, actor.Principal, v1candidate.BenefitRequest, catalog.ServerPolicy, int64, bool) error {
	return nil
}
func (sourceProfileInitialAuthority) AuthorizeOwnerSource(context.Context, *sql.Tx, actor.Principal, v1candidate.OwnerSourceCommand, catalog.ServerPolicy) error {
	return nil
}
func (sourceProfileInitialAuthority) AuthorizePromo(context.Context, *sql.Tx, actor.Principal, string, int64, string) error {
	return nil
}
func (sourceProfileInitialAuthority) AuthorizeCredentialRevoke(_ context.Context, _ *sql.Tx, p actor.Principal, _ string, _ time.Time) error {
	return p.Authorize(actor.Owner, "")
}
func (sourceProfileInitialAuthority) AuthorizeLegalPublication(_ context.Context, _ *sql.Tx, p actor.Principal, _ v1candidate.LegalBundle) error {
	return p.Authorize(actor.Owner, "")
}

type sourceProfileNoopVPNDriver struct{}

func (sourceProfileNoopVPNDriver) Ready(context.Context) error { return nil }
func (sourceProfileNoopVPNDriver) Write(context.Context, v1candidate.VPNWriteScope) (v1candidate.VPNCompletion, error) {
	return v1candidate.VPNCompletion{}, v1candidate.ErrVPNUnavailable
}
func (sourceProfileNoopVPNDriver) Resolve(context.Context, v1candidate.VPNWriteScope) (v1candidate.VPNCompletion, error) {
	return v1candidate.VPNCompletion{}, v1candidate.ErrVPNUnavailable
}
func (sourceProfileNoopVPNDriver) VerifyCompletion(v1candidate.VPNWriteScope, v1candidate.VPNCompletion) error {
	return v1candidate.ErrVPNTerminal
}

type unavailableInitialProvisioner struct{ calls atomic.Int32 }

func (*unavailableInitialProvisioner) Ready(context.Context) error { return nil }
func (p *unavailableInitialProvisioner) EnsureDisabled(context.Context, v1candidate.CredentialProvisionScope) (v1candidate.CredentialProvisioned, error) {
	p.calls.Add(1)
	return v1candidate.CredentialProvisioned{}, v1candidate.ErrVPNUnknown
}
func (*unavailableInitialProvisioner) VerifyDisabled(v1candidate.CredentialProvisionScope, v1candidate.CredentialProvisioned) error {
	return v1candidate.ErrVPNTerminal
}

func TestSourceProfileRestoreSessionsRequireAndRunInitialProvisioner(t *testing.T) {
	f := testutil.R1UnregisteredPaidAt(t, func(ctx context.Context, db *sql.DB) error {
		if err := v1candidate.InstallFresh(ctx, db); err != nil {
			return err
		}
		sales, err := v1candidate.NewSalesStore(db, time.Now, nil)
		if err != nil {
			return err
		}
		_, err = sales.BeginRestore(ctx)
		return err
	}, time.Now().UTC(), uuid.NewString(), 3)
	now := func() time.Time { return *f.Now }
	a, err := v1candidate.NewPeriodAllocator(t.Context(), f.DB, now, nil, nil)
	require.NoError(t, err)
	skew := time.Duration(0)
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	base := sourceProfileNoopVPNDriver{}
	driver, err := v1candidate.NewRestoreVPNDriver(reader, base, now)
	require.NoError(t, err)
	q, err := v1candidate.NewVPNQueue(t.Context(), a, v1candidate.VPNQueuePolicy{Lease: time.Minute, RetryDelay: time.Second}, driver)
	require.NoError(t, err)
	transitions, err := v1candidate.NewTransitionProcessor(a)
	require.NoError(t, err)
	drafts, err := v1candidate.NewDraftStore(t.Context(), f.DB, v1candidate.DraftPolicy{TTL: time.Minute, Limits: orderdraft.Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 10, PSPMaximumMinor: 1000000, DeviceEvidenceRef: "local-simulation-only", PSPEvidenceRef: "local-simulation-only"}, DataPolicyRef: "source-profile-initial-test"}, now)
	require.NoError(t, err)
	legal, err := v1candidate.NewLegalArchive(t.Context(), f.DB, now, sourceProfileInitialAuthority{})
	require.NoError(t, err)
	owner := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "fixture-owner", Role: "admin"})
	_, err = legal.Publish(owner, v1candidate.LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_initial_provision", ExpectedRevision: 0}, v1candidate.LegalBundle{Seller: v1candidate.LegalSeller{Form: "self_employed", Name: "Fixture", Contact: "fixture@example.test", ApprovalRef: "synthetic_only", SettlementProcess: "not_used", ManualRefundProcess: "not_used"}, Terms: "fixture terms", Rules: "fixture rules", Privacy: "fixture privacy"})
	require.NoError(t, err)
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1`, f.Now.Add(-time.Second))
	require.NoError(t, err)
	var financeBefore int
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&financeBefore))
	config := SourceConfig{Sessions: &Sessions{Reader: reader, now: now}, Allocator: a, Drafts: drafts, Queue: q, Transitions: transitions, Authority: sourceProfileInitialAuthority{}, OwnerAuthority: sourceProfileInitialAuthority{}, PromoAuthority: sourceProfileInitialAuthority{}, CredentialAuthority: sourceProfileInitialAuthority{}, WorkerID: "fixture-benefit-worker", Retry: time.Minute, PreviewTTL: time.Minute, PreviewCapacity: 8, Now: now, User: service.NewUserService(nil, nil, nil), Owner: &admin.Handler{}}
	_, err = NewSources(config)
	require.EqualError(t, err, "coherent_r1_initial_provisioner_required")
	provider := &unavailableInitialProvisioner{}
	config.CredentialProvisioner = provider
	profile, err := NewSources(config)
	require.NoError(t, err)
	err = profile.Scheduler.RunR1Once(t.Context())
	require.ErrorIs(t, err, v1candidate.ErrVPNUnknown)
	require.Positive(t, provider.calls.Load())
	var planned, attempted, identities, financeAfter int
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='credential_initial_planned'`).Scan(&planned))
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='credential_initial_attempted'`).Scan(&attempted))
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM remote_identities`).Scan(&identities))
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&financeAfter))
	require.Equal(t, 1, planned)
	require.Equal(t, 1, attempted)
	require.Zero(t, identities, "unknown provision outcome cannot publish an identity")
	require.Equal(t, financeBefore, financeAfter, "credential provisioning cannot create a payment")
}
