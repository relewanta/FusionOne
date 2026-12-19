package v1candidate

// This control fixture is compiled only into the isolated operator test runner.
// Every command invokes the existing application service; it does not modify
// a terminal outcome or turn synthetic provider/native data into external proof.
import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type t067OperatorCommand struct{ ID, Action string }

func TestT067IndependentOperatorLab(t *testing.T) {
	if os.Getenv("FUSION_T067_OPERATOR_LAB") != "1" {
		t.Skip("explicit disposable operator controller only")
	}
	const dir = "/tmp/t067"
	require.NoError(t, os.MkdirAll(dir, 0700))
	// Lost create response is produced by the actual checkout transport and PSP
	// fixture. The operator must inspect it and choose an action; it is not resolved
	// during setup. The bound PSP evidence source is separate from command input.
	unknownDB, checkout, resolver, resolution, sim, _, evidence, unknownOwner, _ := resolutionFixture(t)
	now := resolver.journal.drafts.now()
	unknownAllocator, e := NewPeriodAllocator(t.Context(), unknownDB, func() time.Time { return now }, nil, nil)
	require.NoError(t, e)
	unknownReads, e := NewOrderReads(unknownAllocator, resolver.journal.drafts)
	require.NoError(t, e)
	unknownSales, _, _ := fixtureSales(t, unknownDB, &now)
	unknownOps, e := NewOwnerOperations(unknownReads, unknownSales)
	require.NoError(t, e)
	unknownOps, e = unknownOps.WithCommands(OwnerOperationPorts{Resolver: resolver})
	require.NoError(t, e)
	paidDB, drafts, paid, paidNow, allocator := periodFixture(t)
	paidPeriodSource(t, paidDB, drafts, paid, *paidNow, 67001)
	paidSales, paidOwner, _ := fixtureSales(t, paidDB, paidNow)
	seedOpenSalesFixture(t, paidDB)
	paidReads, e := NewOrderReads(allocator, drafts)
	require.NoError(t, e)
	paidOps, e := NewOwnerOperations(paidReads, paidSales)
	require.NoError(t, e)
	native := quotaNativeSetup(t)
	credentials, e := NewCredentialRevoke(native.q, &credentialFixtureAuthority{})
	require.NoError(t, e)
	revokeReads, e := NewOrderReads(native.s.a, native.d)
	require.NoError(t, e)
	revokeSales, revokeOwner, _ := fixtureSales(t, native.db, native.now)
	seedOpenSalesFixture(t, native.db)
	revokeOps, e := NewOwnerOperations(revokeReads, revokeSales)
	require.NoError(t, e)
	revokeOps, e = revokeOps.WithCommands(OwnerOperationPorts{Credentials: credentials})
	require.NoError(t, e)
	var accountRevision int64
	require.NoError(t, native.db.QueryRow(`SELECT revision FROM users WHERE id=$1`, native.owner).Scan(&accountRevision))
	retry := OwnerOperationCommand{ID: id(67003), Action: "retry_paid", Reason: "operator_lab_retry", OwnerID: paid.OwnerID, OrderID: paid.ID}
	attach := OwnerOperationCommand{ID: resolution.ID, Action: "resolve_invoice", Reason: resolution.Reason, Reference: resolution.EvidenceRef, OwnerID: resolution.Attempt.OwnerID, OrderID: resolution.Attempt.OrderID, AttemptID: resolution.Attempt.ID}
	revoke := OwnerOperationCommand{ID: id(67004), Action: "revoke_request", Reason: "operator_lab_leaked_credentials", OwnerID: native.owner, Revision: accountRevision}
	seen := map[string]bool{}
	result := func(command t067OperatorCommand, value map[string]any) {
		value["command_id"] = command.ID
		value["action"] = command.Action
		raw, err := json.Marshal(value)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "response.new"), raw, 0600))
		require.NoError(t, os.Rename(filepath.Join(dir, "response.new"), filepath.Join(dir, "response.json")))
	}
	inspect := func() map[string]any {
		attempt, err := checkout.journal.Read(t.Context(), resolution.Attempt.ID, resolution.Attempt.OwnerID)
		require.NoError(t, err)
		var periods, paidEvents, revokes, paused int
		require.NoError(t, paidDB.QueryRow(`SELECT count(*) FROM access_periods WHERE source_order=$1`, paid.ID).Scan(&periods))
		require.NoError(t, paidDB.QueryRow(`SELECT count(*) FROM financial_events WHERE order_id=$1 AND kind='paid'`, paid.ID).Scan(&paidEvents))
		require.NoError(t, native.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='credential_revoke_requested' AND id=$1`, id(67004)).Scan(&revokes))
		require.NoError(t, paidDB.QueryRow(`SELECT count(*) FROM sales_policy WHERE scope='all' AND mode='paused'`).Scan(&paused))
		return map[string]any{"outcome": "OBSERVED", "unknown_attempt_state": attempt.State, "psp_creates": sim.creates.Load(), "paid_periods": periods, "paid_events": paidEvents, "revoke_requests": revokes, "sales_paused": paused == 1, "fixture_only": true, "native_terminal_proof": false}
	}
	ready := inspect()
	raw, e := json.Marshal(ready)
	require.NoError(t, e)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ready.json"), raw, 0600))
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(24 * time.Hour)
	defer deadline.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("operator window expired; no acceptance inferred")
		case <-tick.C:
		}
		raw, e := os.ReadFile(filepath.Join(dir, "request.json"))
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		require.NoError(t, e)
		require.NoError(t, os.Remove(filepath.Join(dir, "request.json")))
		var c t067OperatorCommand
		require.NoError(t, json.Unmarshal(raw, &c))
		out := map[string]any{"outcome": "REJECTED", "reason": "unsupported_action"}
		switch c.Action {
		case "inspect":
			out = inspect()
			seen[c.Action] = true
		case "retry-unknown":
			if seen["resolve"] {
				out["reason"] = "invoice_already_resolved_use_inspect"
				break
			}
			if !seen["inspect"] {
				out["reason"] = "inspect_unknown_first"
				break
			}
			before := sim.creates.Load()
			_, err := checkout.Open(t.Context(), resolution.Attempt)
			require.ErrorIs(t, err, ErrAttemptResolution)
			require.Equal(t, before, sim.creates.Load())
			out = map[string]any{"outcome": "DENIED_SAFELY", "attempt": "unknown", "new_psp_creates": 0, "explanation": "timeout is not no-charge; do not create another invoice"}
			seen[c.Action] = true
		case "resolve-missing-proof":
			if seen["resolve"] {
				out["reason"] = "invoice_already_resolved_use_inspect"
				break
			}
			evidence.mode = "missing"
			_, err := unknownOps.Execute(unknownOwner, attach)
			require.ErrorIs(t, err, ErrResolutionProof)
			evidence.mode = ""
			out = map[string]any{"outcome": "DENIED_SAFELY", "reason": "authoritative_bound_evidence_missing", "paid_events_created": 0}
			seen[c.Action] = true
		case "resolve":
			if !seen["retry-unknown"] || !seen["resolve-missing-proof"] {
				out["reason"] = "inspect_and_demonstrate_safe_denial_first"
				break
			}
			out1, err := unknownOps.Execute(unknownOwner, attach)
			require.NoError(t, err)
			require.Equal(t, "resolved", out1.State)
			_, err = unknownOps.Execute(unknownOwner, attach)
			require.NoError(t, err)
			var count int
			require.NoError(t, unknownDB.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&count))
			require.Zero(t, count)
			require.EqualValues(t, 1, sim.creates.Load())
			out = map[string]any{"outcome": "RESOLVED_BOUND_INVOICE", "attempt": "pending", "psp_creates": 1, "paid_events_created": 0, "replay": "same_command_no_duplicate"}
			seen[c.Action] = true
		case "retry-paid":
			for range 2 {
				_, err := paidOps.Execute(paidOwner, retry)
				require.NoError(t, err)
			}
			out = inspect()
			require.Equal(t, 1, out["paid_periods"])
			require.Equal(t, 1, out["paid_events"])
			out["outcome"] = "PAID_RETRY_IDEMPOTENT"
			seen[c.Action] = true
		case "revoke":
			for range 2 {
				_, err := revokeOps.Execute(revokeOwner, revoke)
				require.NoError(t, err)
			}
			state := OwnerOperationCommand{ID: id(67005), Action: "revoke_case", Reason: "operator_lab_check_pending", OwnerID: native.owner, RevokeID: revoke.ID}
			view, err := revokeOps.Execute(revokeOwner, state)
			require.NoError(t, err)
			require.Equal(t, "revoke_requested", view.Case.State)
			state.ID = id(67006)
			state.Action = "revoke_retire"
			_, err = revokeOps.Execute(revokeOwner, state)
			require.ErrorIs(t, err, ErrVPNTerminal)
			out = map[string]any{"outcome": "REVOKE_REQUESTED_FAIL_CLOSED", "native_terminal_proof": false, "forced_retirement": "DENIED", "replay": "one_revoke_request", "next": "retain pending until real terminal/quiescence and counter evidence"}
			seen[c.Action] = true
		case "stop-sales":
			pause := OwnerOperationCommand{ID: id(67007), Action: "sales_change", Reason: "operator_lab_stop_sales", Scope: "all", Mode: "paused", Revision: 1}
			for range 2 {
				_, err := paidOps.Execute(paidOwner, pause)
				require.NoError(t, err)
			}
			pause.ID = id(67008)
			pause.Mode = "open"
			_, err := paidOps.Execute(paidOwner, pause)
			require.Error(t, err)
			out = inspect()
			require.Equal(t, true, out["sales_paused"])
			out["outcome"] = "SALES_PAUSED_RESUME_DENIED"
			seen[c.Action] = true
		case "finish":
			complete := true
			for _, action := range []string{"retry-unknown", "resolve-missing-proof", "resolve", "retry-paid", "revoke", "stop-sales"} {
				complete = complete && seen[action]
			}
			if complete {
				out = inspect()
				out["outcome"] = "SCENARIO_COMPLETE_AWAITING_OPERATOR_ATTESTATION"
				out["independent_acceptance"] = "UNRUN_UNTIL_REAL_OPERATOR_REPORT"
				result(c, out)
				// The result is on tmpfs. Keep it readable until the controller
				// has received it, then let the test exit and clean up its DBs.
				require.Eventually(t, func() bool {
					ack, err := os.ReadFile(filepath.Join(dir, "finish-ack"))
					return err == nil && string(ack) == c.ID
				}, 20*time.Second, 100*time.Millisecond)
				return
			}
			out["reason"] = "required_operator_actions_incomplete"
		}
		result(c, out)
	}
}
