package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/payment"
)

type resolutionAuthorityFixture struct{ revoked atomic.Bool }

func (a *resolutionAuthorityFixture) AuthorizeResolution(_ context.Context, _ *sql.Tx, p actor.Principal, now time.Time) error {
	fingerprint, issued, expires, present := p.StaffSessionProof()
	if a.revoked.Load() || !present || fingerprint != "synthetic_session" || issued.After(now) || !expires.After(now) {
		return actor.ErrForbidden
	}
	return nil
}

type resolutionEvidenceFixture struct {
	provider *payment.ExactPlatega
	calls    atomic.Int32
	mode     string
	after    func()
}

func (e *resolutionEvidenceFixture) ResolveAttemptEvidence(ctx context.Context, a AttemptRecord, ref string) (AttemptResolutionEvidence, error) {
	e.calls.Add(1)
	if e.after != nil {
		e.after()
	}
	switch e.mode {
	case "missing":
		return AttemptResolutionEvidence{Reference: ref}, nil
	case "no_charge", "wrong_no_charge":
		f := noChargeFixture(a)
		f.Reference = ref
		f.Origin = "verified_registry"
		if e.mode == "wrong_no_charge" {
			f.AmountMinor++
		}
		return AttemptResolutionEvidence{Reference: ref, NoCharge: &f}, nil
	}
	expected := exactAttemptContext(a)
	if e.mode == "wrong_binding" {
		expected.AmountMinor++
	}
	status, err := e.provider.Lookup(ctx, expected, checkoutTx)
	if e.mode == "no_url" {
		return AttemptResolutionEvidence{Reference: ref, Status: status}, err
	}
	return AttemptResolutionEvidence{Reference: ref, Status: status, PayURL: "https://pay.example.test/fixture?opaque=private-link"}, err
}
func resolutionFixture(t *testing.T) (*sql.DB, *Checkout, *AttemptResolver, AttemptResolutionCommand, *checkoutSimulator, *resolutionAuthorityFixture, *resolutionEvidenceFixture, context.Context, *checkoutVault) {
	t.Helper()
	db, checkout, j, c, sim, vault, now := checkoutFixture(t, true)
	sim.mode.Store("lost_response")
	_, err := checkout.Open(context.Background(), c)
	require.ErrorIs(t, err, ErrAttemptResolution)
	a, err := j.Read(context.Background(), c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "unknown", a.State)
	require.Empty(t, a.ExternalTx)
	authority := &resolutionAuthorityFixture{}
	evidence := &resolutionEvidenceFixture{provider: checkout.provider.(*payment.ExactPlatega)}
	resolver, err := NewAttemptResolver(j, checkout.guard, authority, evidence)
	require.NoError(t, err)
	return db, checkout, resolver, AttemptResolutionCommand{id(9600), "attach_invoice", "operator_resolve", "fixture_registry_reference", c}, sim, authority, evidence, salesOwner(*now), vault
}
func TestAttemptResolutionSQLLostResponseConcurrentAttachAndReplay(t *testing.T) {
	db, checkout, resolver, c, sim, _, evidence, owner, _ := resolutionFixture(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := resolver.Resolve(owner, c); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	replay, err := resolver.Resolve(owner, c)
	require.NoError(t, err)
	require.True(t, replay.Duplicate)
	require.Equal(t, checkoutTx, replay.ExternalTx)
	require.EqualValues(t, 1, sim.creates.Load())
	require.EqualValues(t, 1, sim.transactions.Load())
	require.LessOrEqual(t, evidence.calls.Load(), int32(2))
	a, err := checkout.journal.Read(context.Background(), c.Attempt.ID, c.Attempt.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "pending", a.State)
	require.Equal(t, checkoutTx, a.ExternalTx)
	var raw []byte
	require.NoError(t, db.QueryRow(`SELECT safe_diff FROM admin_audit WHERE id=$1`, c.ID).Scan(&raw))
	require.True(t, json.Valid(raw))
	require.False(t, strings.Contains(string(raw), "https://"))
	require.False(t, strings.Contains(string(raw), "opaque="))
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='attempt_resolved'`).Scan(&n))
	require.Equal(t, 1, n)
	c.Reason = "changed_reason"
	_, err = resolver.Resolve(owner, c)
	require.ErrorIs(t, err, ErrResolutionConflict)
}

func TestAttemptResolutionSQLSnapshotLostResponseReplay(t *testing.T) {
	_, checkout, _, c, sim, authority, evidence, owner, _ := resolutionFixture(t)
	resolver, err := NewSnapshotAttemptResolver(checkout.journal, authority, evidence)
	require.NoError(t, err)
	result, err := resolver.Resolve(owner, c)
	require.NoError(t, err)
	require.Equal(t, checkoutTx, result.ExternalTx)
	replay, err := resolver.Resolve(owner, c)
	require.NoError(t, err)
	require.True(t, replay.Duplicate)
	require.EqualValues(t, 1, sim.creates.Load())
	require.EqualValues(t, 1, sim.transactions.Load())
}

func TestAttemptResolutionSQLVerifiedTransactionWithoutURLDoesNotRecreate(t *testing.T) {
	db, checkout, resolver, c, sim, _, evidence, owner, _ := resolutionFixture(t)
	evidence.mode = "no_url"
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := resolver.Resolve(owner, c); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	replay, err := resolver.Resolve(owner, c)
	require.NoError(t, err)
	require.True(t, replay.Duplicate)
	require.True(t, replay.LinkedWithoutURL)
	require.Equal(t, checkoutTx, replay.ExternalTx)
	attempt, err := checkout.journal.Read(context.Background(), c.Attempt.ID, c.Attempt.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "unknown", attempt.State)
	require.Equal(t, checkoutTx, attempt.ExternalTx)
	require.Empty(t, attempt.payURL)
	_, err = checkout.Open(context.Background(), c.Attempt)
	require.ErrorIs(t, err, ErrAttemptResolution)
	require.EqualValues(t, 1, sim.creates.Load())
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='attempt_resolved'`).Scan(&count))
	require.Equal(t, 1, count)
}

func TestAttemptResolutionSQLSnapshotVerifiedTransactionWithoutURL(t *testing.T) {
	_, checkout, _, c, sim, authority, evidence, owner, _ := resolutionFixture(t)
	evidence.mode = "no_url"
	resolver, err := NewSnapshotAttemptResolver(checkout.journal, authority, evidence)
	require.NoError(t, err)
	result, err := resolver.Resolve(owner, c)
	require.NoError(t, err)
	require.True(t, result.LinkedWithoutURL)
	result, err = resolver.Resolve(owner, c)
	require.NoError(t, err)
	require.True(t, result.Duplicate)
	a, err := checkout.journal.Read(context.Background(), c.Attempt.ID, c.Attempt.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "unknown", a.State)
	require.Equal(t, checkoutTx, a.ExternalTx)
	require.EqualValues(t, 1, sim.creates.Load())
}
func TestAttemptResolutionSQLNoChargeNeedsExactServerProofAndAtomicAudit(t *testing.T) {
	db, _, j, c, now := attemptFixtureSQL(t)
	ctx := context.Background()
	_, err := j.Claim(ctx, c)
	require.NoError(t, err)
	require.NoError(t, j.MarkUnknown(ctx, c))
	// Reuse a valid guard, but no-charge never performs provider create/lookup or
	// writes a fabricated capsule. The server registry proof is explicit TEST data.
	_, checkout, _, _, _, _, _ := checkoutFixture(t, true)
	evidence := &resolutionEvidenceFixture{mode: "missing"}
	auth := &resolutionAuthorityFixture{}
	resolver, err := NewAttemptResolver(j, checkout.guard, auth, evidence)
	require.NoError(t, err)
	command := AttemptResolutionCommand{id(9610), "no_charge", "operator_resolve", "fixture_no_charge", c}
	owner := salesOwner(*now)
	_, err = resolver.Resolve(owner, command)
	require.ErrorIs(t, err, ErrNoChargeProof)
	evidence.mode = "wrong_no_charge"
	_, err = resolver.Resolve(owner, command)
	require.ErrorIs(t, err, ErrNoChargeProof)
	evidence.mode = "no_charge"
	exec(t, db, `CREATE FUNCTION fail_resolution_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='attempt_resolved' THEN RAISE EXCEPTION 'fixture fault'; END IF; RETURN NEW; END $$;CREATE TRIGGER fail_resolution_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_resolution_audit()`)
	_, err = resolver.Resolve(owner, command)
	require.Error(t, err)
	a, err := j.Read(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "unknown", a.State)
	exec(t, db, `DROP TRIGGER fail_resolution_audit ON admin_audit`)
	result, err := resolver.Resolve(owner, command)
	require.NoError(t, err)
	require.Empty(t, result.ExternalTx)
	replay, err := resolver.Resolve(owner, command)
	require.NoError(t, err)
	require.True(t, replay.Duplicate)
	a, err = j.Read(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "definite_no_charge", a.ProviderStatus)
	// This command never refunds money, creates rights or erases financial facts.
	events, jobs, rights := moneyCounts(t, db)
	require.Zero(t, events)
	require.Zero(t, jobs)
	require.Zero(t, rights)
}
func TestAttemptResolutionSQLCurrentAuthorityAndBindingCloseOnFailure(t *testing.T) {
	_, checkout, resolver, c, sim, authority, evidence, owner, _ := resolutionFixture(t)
	moderator := actor.WithContext(owner, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "fixture-moderator", Role: "moderator"})
	_, err := resolver.Resolve(moderator, c)
	require.ErrorIs(t, err, actor.ErrForbidden)
	require.Zero(t, evidence.calls.Load())
	evidence.mode = "wrong_binding"
	_, err = resolver.Resolve(owner, c)
	require.Error(t, err)
	evidence.mode = "invoice"
	evidence.after = func() { authority.revoked.Store(true) }
	_, err = resolver.Resolve(owner, c)
	require.ErrorIs(t, err, actor.ErrForbidden)
	a, err := checkout.journal.Read(context.Background(), c.Attempt.ID, c.Attempt.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "unknown", a.State)
	require.Empty(t, a.ExternalTx)
	require.EqualValues(t, 1, sim.creates.Load())
}
func TestAttemptResolutionSQLVaultOrSQLFailureRetainsUnknownAndRetry(t *testing.T) {
	db, checkout, resolver, c, sim, _, _, owner, vault := resolutionFixture(t)
	vault.fail = "transaction"
	_, err := resolver.Resolve(owner, c)
	require.Error(t, err)
	before, err := checkout.journal.Read(context.Background(), c.Attempt.ID, c.Attempt.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "unknown", before.State)
	require.Empty(t, before.ExternalTx)
	vault.fail = ""
	exec(t, db, `CREATE FUNCTION fail_resolution_attach() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='attempt_resolved' THEN RAISE EXCEPTION 'fixture fault'; END IF; RETURN NEW; END $$;CREATE TRIGGER fail_resolution_attach BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_resolution_attach()`)
	_, err = resolver.Resolve(owner, c)
	require.Error(t, err)
	a, err := checkout.journal.Read(context.Background(), c.Attempt.ID, c.Attempt.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "unknown", a.State)
	require.Empty(t, a.ExternalTx)
	exec(t, db, `DROP TRIGGER fail_resolution_attach ON admin_audit`)
	_, err = resolver.Resolve(owner, c)
	require.NoError(t, err)
	require.EqualValues(t, 1, sim.creates.Load())
}
