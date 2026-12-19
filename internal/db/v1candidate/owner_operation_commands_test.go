package v1candidate

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
)

func TestOwnerOperationSQLPaidRetryConcurrentReplayAuditAndCurrentAuthority(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	paidPeriodSource(t, db, d, c, *now, 52101)
	sales, owner, guard := fixtureSales(t, db, now)
	seedOpenSalesFixture(t, db)
	reads, err := NewOrderReads(a, d)
	require.NoError(t, err)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	cmd := OwnerOperationCommand{ID: id(52102), Action: "retry_paid", Reason: "owner_paid_retry", OwnerID: c.OwnerID, OrderID: c.ID}
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := ops.Execute(owner, cmd); results <- e }()
	}
	wg.Wait()
	close(results)
	for e := range results {
		require.NoError(t, e)
	}
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods WHERE user_id=$1`, c.OwnerID).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events WHERE order_id=$1`, c.ID).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE id=$1 AND action='owner_operation_requested'`, cmd.ID).Scan(&count))
	require.Equal(t, 1, count)
	changed := cmd
	changed.Reason = "changed_reason"
	_, err = ops.Execute(owner, changed)
	require.ErrorIs(t, err, ErrResolutionConflict)
	guard.revoked = true
	_, err = ops.Execute(owner, cmd)
	require.ErrorIs(t, err, actor.ErrForbidden)
	guard.revoked = false
	unknown := cmd
	unknown.ID = id(52103)
	unknown.OrderID = id(52104)
	_, err = ops.Execute(owner, unknown)
	require.Error(t, err)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE id=$1`, unknown.ID).Scan(&count))
	require.Zero(t, count)
	// A failed allocation cannot leave a success/audit receipt or synthesize paid.
	unpaid := c
	unpaid.ID = id(52105)
	_, err = d.CreateOrdinary(context.Background(), unpaid)
	require.NoError(t, err)
	unknown.ID = id(52106)
	unknown.OrderID = unpaid.ID
	_, err = ops.Execute(owner, unknown)
	require.Error(t, err)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE id=$1`, unknown.ID).Scan(&count))
	require.Zero(t, count)
	// Sales stop is the existing CAS/current-authority command, including resume guard.
	pause := OwnerOperationCommand{ID: id(52107), Action: "sales_change", Reason: "owner_pause", Scope: "all", Mode: "paused", Revision: 1}
	_, err = ops.Execute(owner, pause)
	require.NoError(t, err)
	_, err = ops.Execute(owner, pause)
	require.NoError(t, err)
	pause.ID = id(52108)
	pause.Mode = "open"
	_, err = ops.Execute(owner, pause)
	require.Error(t, err)
}

func TestOwnerNativeUnknownRequiresExplicitT092RiskAndExactAttempt(t *testing.T) {
	command := OwnerOperationCommand{ID: id(52900), Action: "resolve_native_unknown", Reason: "t092_panel_observation", OwnerID: id(52901), IdentityID: id(52902), AttemptID: id(52903), Revision: 10, Confirmation: "T092_STOCK_OBSERVATION_ACCEPTED"}
	require.True(t, validOperation(command))
	wrong := command
	wrong.Confirmation = ""
	require.False(t, validOperation(wrong))
	wrong = command
	wrong.AttemptID = ""
	require.False(t, validOperation(wrong))
	wrong = command
	wrong.OrderID = id(52904)
	require.False(t, validOperation(wrong), "unused fields must not become hidden resolution facts")
}

func TestOwnerOperationSQLRefundReferenceBindingAndProof(t *testing.T) {
	db, refund, c, auth, owner, m, _ := refundFixture(t)
	now := auth.now.Add(time.Second)
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return now }, nil, nil)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, m.journal.drafts)
	require.NoError(t, err)
	sales, _, _ := fixtureSales(t, db, &now)
	seedOpenSalesFixture(t, db)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	ops, err = ops.WithCommands(OwnerOperationPorts{Refunds: refund})
	require.NoError(t, err)
	cmd := OwnerOperationCommand{ID: c.ID, Action: "refund_request", Reason: c.Reason, OwnerID: c.Attempt.OwnerID, OrderID: c.Attempt.OrderID, AttemptID: c.Attempt.ID, Reference: c.Reference, AmountMinor: c.AmountMinor}
	out, err := ops.Execute(owner, cmd)
	require.NoError(t, err)
	require.Equal(t, "requested", out.State)
	_, err = ops.Execute(owner, cmd)
	require.NoError(t, err)
	confirm := OwnerOperationCommand{ID: id(52121), Action: "refund_confirm", Reason: "owner_confirmation", OwnerID: cmd.OwnerID, OrderID: cmd.OrderID, AttemptID: cmd.AttemptID, RequestID: cmd.ID, Reference: "fixture_confirmation"}
	auth.confirmed = false
	_, err = ops.Execute(owner, confirm)
	require.ErrorIs(t, err, ErrRefundProof)
	auth.confirmed = true
	out, err = ops.Execute(owner, confirm)
	require.NoError(t, err)
	require.Equal(t, "refund_recorded", out.State)
	_, err = ops.Execute(owner, confirm)
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events WHERE kind='refund'`).Scan(&count))
	require.Equal(t, 1, count)
	confirm.OwnerID = userB
	_, err = ops.Execute(owner, confirm)
	require.Error(t, err)
	missing := cmd
	missing.ID = id(52122)
	missing.Action = "resolve_invoice"
	missing.AmountMinor = 0
	_, err = ops.Execute(owner, missing)
	require.ErrorIs(t, err, ErrOperationUnavailable)
	auth.revoked.Store(true)
	_, err = ops.Execute(owner, cmd)
	require.ErrorIs(t, err, actor.ErrForbidden)
}

func TestOwnerOperationSQLRefundRequestOnlyDuringPause(t *testing.T) {
	db, refund, c, auth, owner, money, _ := refundFixture(t)
	now := auth.now.Add(time.Second)
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return now }, nil, nil)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, money.journal.drafts)
	require.NoError(t, err)
	sales, _, _ := fixtureSales(t, db, &now)
	seedOpenSalesFixture(t, db)
	_, err = sales.Change(owner, SalesChange{id(52123), "all", "paused", "owner_pause", 1})
	require.NoError(t, err)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	ops, err = ops.WithCommands(OwnerOperationPorts{Refunds: refund, RefundRequestsOnly: true})
	require.NoError(t, err)
	require.Contains(t, ops.actions(), "refund_request")
	require.NotContains(t, ops.actions(), "refund_confirm")
	cmd := OwnerOperationCommand{ID: c.ID, Action: "refund_request", Reason: c.Reason, OwnerID: c.Attempt.OwnerID, OrderID: c.Attempt.OrderID, AttemptID: c.Attempt.ID, Reference: c.Reference, AmountMinor: c.AmountMinor}
	for range 2 {
		_, err = ops.Execute(owner, cmd)
		require.NoError(t, err)
	}
	confirm := OwnerOperationCommand{ID: id(52124), Action: "refund_confirm", Reason: "confirmation", OwnerID: cmd.OwnerID, OrderID: cmd.OrderID, AttemptID: cmd.AttemptID, RequestID: cmd.ID, Reference: "fixture_confirmation"}
	_, err = ops.Execute(owner, confirm)
	require.ErrorIs(t, err, ErrOperationUnavailable)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM refund_requests WHERE id=$1`, c.ID).Scan(&count))
	require.Equal(t, 1, count)
}
func TestOwnerOperationSQLResolveUnknownThroughTrustedEvidenceOnly(t *testing.T) {
	db, _, resolver, c, _, _, evidence, owner, _ := resolutionFixture(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// Use fixture's managed clock/session time, not this process's wall clock.
	now = resolver.journal.drafts.now()
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return now }, nil, nil)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, resolver.journal.drafts)
	require.NoError(t, err)
	sales, _, _ := fixtureSales(t, db, &now)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	ops, err = ops.WithCommands(OwnerOperationPorts{Resolver: resolver})
	require.NoError(t, err)
	cmd := OwnerOperationCommand{ID: c.ID, Action: "resolve_invoice", Reason: c.Reason, Reference: c.EvidenceRef, OwnerID: c.Attempt.OwnerID, OrderID: c.Attempt.OrderID, AttemptID: c.Attempt.ID}
	evidence.mode = "missing"
	_, err = ops.Execute(owner, cmd)
	require.ErrorIs(t, err, ErrResolutionProof)
	evidence.mode = ""
	out, err := ops.Execute(owner, cmd)
	require.NoError(t, err)
	require.Equal(t, "resolved", out.State)
	_, err = ops.Execute(owner, cmd)
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&count))
	require.Zero(t, count, "invoice resolution cannot invent verified paid time or issue rights")
	cmd.Reference = "changed"
	_, err = ops.Execute(owner, cmd)
	require.ErrorIs(t, err, ErrResolutionConflict)
}

func TestOwnerOperationSQLResolvedIDWithoutURLRemainsPending(t *testing.T) {
	db, _, resolver, c, _, _, evidence, owner, _ := resolutionFixture(t)
	now := resolver.journal.drafts.now()
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return now }, nil, nil)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, resolver.journal.drafts)
	require.NoError(t, err)
	sales, _, _ := fixtureSales(t, db, &now)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	ops, err = ops.WithCommands(OwnerOperationPorts{Resolver: resolver})
	require.NoError(t, err)
	evidence.mode = "no_url"
	cmd := OwnerOperationCommand{ID: c.ID, Action: "resolve_invoice", Reason: c.Reason, Reference: c.EvidenceRef, OwnerID: c.Attempt.OwnerID, OrderID: c.Attempt.OrderID, AttemptID: c.Attempt.ID}
	out, err := ops.Execute(owner, cmd)
	require.NoError(t, err)
	require.Equal(t, "linked_no_url", out.State)
	replay, err := ops.Execute(owner, cmd)
	require.NoError(t, err)
	require.Equal(t, "linked_no_url", replay.State)
}
func TestOwnerOperationPublicCommandRejectsUnusedFacts(t *testing.T) {
	cmd := OwnerOperationCommand{ID: id(52140), Action: "retry_paid", OwnerID: userA, OrderID: id(52141), Reason: "fixture_reason"}
	require.True(t, validOperation(cmd))
	cmd.AmountMinor = 1
	require.False(t, validOperation(cmd))
	cmd.AmountMinor = 0
	cmd.Reference = "no_charge"
	require.False(t, validOperation(cmd))
	cmd.Reference = ""
	cmd.Action = "unknown"
	require.False(t, validOperation(cmd))
}
func TestOwnerOperationSQLAddonAndQuotaRetryKeepSingleSource(t *testing.T) {
	t.Run("addon", func(t *testing.T) {
		db, d, a, c, addon, now := addonDraftFixture(t)
		draft, err := d.CreateAddon(context.Background(), addon)
		require.NoError(t, err)
		recordAddonPaidFixture(t, db, draft, now.Add(time.Microsecond), 52150)
		*now = now.Add(time.Millisecond)
		reads, err := NewOrderReads(a, d)
		require.NoError(t, err)
		sales, owner, guard := fixtureSales(t, db, now)
		seedOpenSalesFixture(t, db)
		ops, err := NewOwnerOperations(reads, sales)
		require.NoError(t, err)
		cmd := OwnerOperationCommand{ID: id(52152), Action: "retry_paid", Reason: "retry_addon", OwnerID: c.OwnerID, OrderID: draft.ID}
		_, err = ops.Execute(owner, cmd)
		require.NoError(t, err)
		_, err = ops.Execute(owner, cmd)
		require.NoError(t, err)
		var n int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM device_extensions WHERE source_order=$1`, draft.ID).Scan(&n))
		require.Equal(t, 1, n)
		guard.revoked = true
		_, err = ops.Execute(owner, cmd)
		require.ErrorIs(t, err, actor.ErrForbidden)
	})
	t.Run("quota", func(t *testing.T) {
		db, q, d, c, now := paidQuotaFixture(t)
		reads, err := NewOrderReads(q.a, d)
		require.NoError(t, err)
		sales, owner, guard := fixtureSales(t, db, now)
		seedOpenSalesFixture(t, db)
		ops, err := NewOwnerOperations(reads, sales)
		require.NoError(t, err)
		cmd := OwnerOperationCommand{ID: id(52160), Action: "retry_paid", Reason: "retry_quota", OwnerID: c.OwnerID, OrderID: c.ID}
		_, err = ops.Execute(owner, cmd)
		require.NoError(t, err)
		_, err = ops.Execute(owner, cmd)
		require.NoError(t, err)
		var n int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM bypass_grants WHERE source_order=$1`, c.ID).Scan(&n))
		require.Equal(t, 1, n)
		guard.revoked = true
		_, err = ops.Execute(owner, cmd)
		require.ErrorIs(t, err, actor.ErrForbidden)
	})
}
func TestOwnerOperationSQLRevokeCaseAndProjectionUseExistingFences(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	owner := salesOwner(*f.now)
	auth := &credentialFixtureAuthority{}
	credentials, err := NewCredentialRevoke(f.q, auth)
	require.NoError(t, err)
	reads, err := NewOrderReads(f.s.a, f.d)
	require.NoError(t, err)
	sales, _, _ := fixtureSales(t, f.db, f.now)
	seedOpenSalesFixture(t, f.db)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	ops, err = ops.WithCommands(OwnerOperationPorts{Credentials: credentials})
	require.NoError(t, err)
	var rev int64
	require.NoError(t, f.db.QueryRow(`SELECT revision FROM users WHERE id=$1`, f.owner).Scan(&rev))
	cmd := OwnerOperationCommand{ID: id(52170), Action: "revoke_request", Reason: "leaked_configs", OwnerID: f.owner, Revision: rev}
	_, err = ops.Execute(owner, cmd)
	require.NoError(t, err)
	_, err = ops.Execute(owner, cmd)
	require.NoError(t, err)
	status := OwnerOperationCommand{ID: id(52171), Action: "revoke_case", Reason: "check_pending", OwnerID: f.owner, RevokeID: cmd.ID}
	out, err := ops.Execute(owner, status)
	require.NoError(t, err)
	require.Equal(t, "revoke_requested", out.Case.State)
	retire := status
	retire.ID = id(52172)
	retire.Action = "revoke_retire"
	_, err = ops.Execute(owner, retire)
	require.ErrorIs(t, err, ErrVPNTerminal, "unknown/native pending cannot be retired by owner assertion")
	retry := OwnerOperationCommand{ID: id(52173), Action: "retry_projection", Reason: "retry_delivery", OwnerID: f.owner, IdentityID: f.ordinary}
	_, err = ops.Execute(owner, retry)
	require.NoError(t, err)
	_, err = ops.Execute(owner, retry)
	require.NoError(t, err)
	foreign := retry
	foreign.ID = id(52174)
	foreign.OwnerID = userB
	_, err = ops.Execute(owner, foreign)
	require.Error(t, err)
	auth.session.revoked = true
	_, err = ops.Execute(owner, status)
	require.ErrorIs(t, err, actor.ErrForbidden)
	auth.session.revoked = false
	drainQuotaFixture(t, &f)
	// No quota-counter terminal evidence was forged; either native/counter proof
	// remains pending, or the existing retirement barrier decides terminal state.
	view, err := ops.Read(owner, f.owner, 50)
	require.NoError(t, err)
	require.Len(t, view.Revokes, 1)
	var count int
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM financial_events WHERE kind='paid'`).Scan(&count))
	require.Equal(t, 2, count)
}

type operationCounterFixture struct {
	f      *quotaNativeFixture
	called int
	after  func()
}

func (c *operationCounterFixture) ResolveReissueCounter(_ context.Context, owner, command, reference string) (QuotaObservation, error) {
	c.called++
	v := quotaEvidence(*c.f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "owner_counter")
	v.Reference = reference
	err := c.f.db.QueryRow(`SELECT id FROM remote_identities WHERE user_id=$1 AND mode='bypass' AND state='current'`, owner).Scan(&v.ReplacementID)
	if c.after != nil {
		c.after()
	}
	return v, err
}
func TestOwnerOperationSQLReissueTrustedCounterAndRevokedDuringLookup(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	owner := salesOwner(*f.now)
	_, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 0, "owner_open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "owner_used"), false)
	require.NoError(t, err)
	auth := &credentialFixtureAuthority{}
	credentials, err := NewCredentialRevoke(f.q, auth)
	require.NoError(t, err)
	credentials, err = credentials.WithProvisioner(&provisionFixture{})
	require.NoError(t, err)
	reads, err := NewOrderReads(f.s.a, f.d)
	require.NoError(t, err)
	sales, _, _ := fixtureSales(t, f.db, f.now)
	seedOpenSalesFixture(t, f.db)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	counter := &operationCounterFixture{f: &f}
	ops, err = ops.WithCommands(OwnerOperationPorts{Credentials: credentials, Counter: counter})
	require.NoError(t, err)
	var rev int64
	require.NoError(t, f.db.QueryRow(`SELECT revision FROM users WHERE id=$1`, f.owner).Scan(&rev))
	c := OwnerOperationCommand{ID: id(52180), Action: "revoke_request", Reason: "leaked_credentials", OwnerID: f.owner, Revision: rev}
	_, err = ops.Execute(owner, c)
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "owner_settled"), true)
	require.NoError(t, err)
	step := OwnerOperationCommand{ID: id(52181), Action: "revoke_retire", Reason: "retire_terminal", OwnerID: f.owner, RevokeID: c.ID}
	_, err = ops.Execute(owner, step)
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	step.ID = id(52182)
	step.Action = "revoke_reissue"
	out, err := ops.Execute(owner, step)
	require.NoError(t, err)
	require.True(t, out.Case.NativePending)
	_, err = ops.Execute(owner, step)
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	step.ID = id(52183)
	step.Action = "revoke_counter"
	step.Reference = "fixture_counter_owner_reference"
	counter.after = func() { auth.session.revoked = true }
	_, err = ops.Execute(owner, step)
	require.ErrorIs(t, err, actor.ErrForbidden)
	require.Equal(t, 1, counter.called)
	auth.session.revoked = false
	counter.after = nil
	out, err = ops.Execute(owner, step)
	require.NoError(t, err)
	require.True(t, out.Case.CounterPending, "replacement counter stays closed until an authenticated fresh native baseline opens")
	_, err = ops.Execute(owner, step)
	require.NoError(t, err)
	var remaining int64
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes-billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&remaining))
	require.EqualValues(t, 7_000_000_000, remaining)
}
func TestOwnerOperationSQLResolveNoChargeNeverCreatesPayment(t *testing.T) {
	db, _, resolver, c, _, _, proof, owner, _ := resolutionFixture(t)
	now := resolver.journal.drafts.now()
	proof.mode = "no_charge"
	a, err := NewPeriodAllocator(context.Background(), db, func() time.Time { return now }, nil, nil)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, resolver.journal.drafts)
	require.NoError(t, err)
	sales, _, _ := fixtureSales(t, db, &now)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	ops, err = ops.WithCommands(OwnerOperationPorts{Resolver: resolver})
	require.NoError(t, err)
	cmd := OwnerOperationCommand{ID: c.ID, Action: "resolve_no_charge", Reason: c.Reason, Reference: c.EvidenceRef, OwnerID: c.Attempt.OwnerID, OrderID: c.Attempt.OrderID, AttemptID: c.Attempt.ID}
	_, err = ops.Execute(owner, cmd)
	require.NoError(t, err)
	_, err = ops.Execute(owner, cmd)
	require.NoError(t, err)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&n))
	require.Zero(t, n)
}
func TestOwnerOperationSQLSelectedInflightFilterPrecedesLimit(t *testing.T) {
	db, _, drafts, c, now := draftFixture(t)
	ctx := context.Background()
	seedOpenSalesFixture(t, db)
	journal, err := NewAttemptJournal(drafts)
	require.NoError(t, err)
	for i, owner := range []string{userA, userB} {
		dc := c
		dc.ID = id(52200 + i)
		dc.OwnerID = owner
		d, err := drafts.CreateOrdinary(ctx, dc)
		require.NoError(t, err)
		ac := AttemptCommand{ID: id(52210 + i), OrderID: dc.ID, OwnerID: owner, Provider: "fixture", Merchant: "fixture", SnapshotHash: d.Quote.Hash()}
		_, err = journal.Claim(ctx, ac)
		require.NoError(t, err)
		require.NoError(t, journal.admitCreate(ctx, ac))
	}
	a, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	reads, err := NewOrderReads(a, drafts)
	require.NoError(t, err)
	sales, owner, _ := fixtureSales(t, db, now)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	view, err := ops.Read(owner, userB, 1)
	require.NoError(t, err)
	require.Len(t, view.InFlight, 1)
	require.Equal(t, userB, view.InFlight[0].OwnerID)
	all, err := sales.InFlight(owner, 100)
	require.NoError(t, err)
	require.Len(t, all, 2)
}
