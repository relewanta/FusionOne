package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

var ErrOperationUnavailable = errors.New("owner_operation_capability_unavailable")

// Telemetry is a trusted server binding, not an operator-supplied counter fact.
type OperationCounterResolver interface {
	ResolveReissueCounter(context.Context, string, string, string) (QuotaObservation, error)
}
type OwnerOperationPorts struct {
	Resolver           *AttemptResolver
	Refunds            *RefundStore
	RefundRequestsOnly bool
	RefundBenefits     *RefundBenefits
	Credentials        *CredentialRevoke
	Counter            OperationCounterResolver
	NativeQueue        *VPNQueue
}

func (s *OwnerOperations) WithCommands(p OwnerOperationPorts) (*OwnerOperations, error) {
	if s == nil || s.reads == nil || s.readOnly || (p.Resolver != nil && p.Resolver.journal.drafts != s.reads.drafts) || (p.Refunds != nil && p.Refunds.journal.drafts != s.reads.drafts) || (p.RefundRequestsOnly && p.Refunds == nil) || (p.Credentials != nil && p.Credentials.q.periods != s.reads.a) || (p.Counter != nil && p.Credentials == nil) {
		return nil, orderdraft.ErrInvalid
	}
	if p.RefundBenefits != nil && p.RefundBenefits.a != s.reads.a {
		return nil, orderdraft.ErrInvalid
	}
	if p.Counter == nil && p.Credentials != nil && p.Credentials.provisioner != nil && s.reads.a.quota != nil {
		if stock, ok := s.reads.a.quota.counter.(*StockQuotaSource); ok && stock != nil {
			p.Counter = p.Credentials
		}
	}
	copy := *s
	copy.ports = p
	return &copy, nil
}

// References only. The trusted stores resolve immutable attempt binding and
// independently verify invoice/no-charge/refund/native facts. No client facts.
type OwnerOperationCommand struct {
	ID            string `json:"command_id"`
	Action        string `json:"action"`
	Reason        string `json:"reason"`
	OwnerID       string `json:"user_id,omitempty"`
	OrderID       string `json:"order_id,omitempty"`
	AttemptID     string `json:"attempt_id,omitempty"`
	RequestID     string `json:"request_id,omitempty"`
	RevokeID      string `json:"revoke_id,omitempty"`
	IdentityID    string `json:"identity_id,omitempty"`
	Reference     string `json:"reference,omitempty"`
	AmountMinor   int64  `json:"amount_minor,string,omitempty"`
	Revision      int64  `json:"revision,string,omitempty"`
	Scope         string `json:"scope,omitempty"`
	Mode          string `json:"mode,omitempty"`
	RefundEventID string `json:"refund_event_id,omitempty"`
	UnusedBytes   int64  `json:"unused_bytes,string,omitempty"`
	Confirmation  string `json:"confirmation,omitempty"`
}
type OwnerOperationResult struct {
	ID              string              `json:"command_id"`
	Action          string              `json:"action"`
	State           string              `json:"state"`
	Case            *CredentialCase     `json:"case,omitempty"`
	StockResolution *VPNStockResolution `json:"stock_resolution,omitempty"`
}

func (s *OwnerOperations) actions() []string {
	if s.readOnly {
		return []string{"sales_change"}
	}
	out := []string{"retry_paid", "retry_projection", "sales_change"}
	if s.ports.RefundBenefits != nil && s.ports.RefundBenefits.authority != nil {
		out = append(out, "refund_compensate")
	}
	if s.ports.NativeQueue != nil && s.ports.NativeQueue.periods == s.reads.a && s.ports.NativeQueue.SupportsCurrentTargetResolution() {
		out = append(out, "resolve_native_unknown")
	}
	if s.ports.Resolver != nil && s.ports.Resolver.evidence != nil {
		out = append(out, "resolve_invoice")
		noCharge, declared := s.ports.Resolver.evidence.(interface{ NoChargeSupported() bool })
		if !declared || noCharge.NoChargeSupported() {
			out = append(out, "resolve_no_charge")
		}
	}
	if s.ports.Refunds != nil {
		out = append(out, "refund_request")
		if !s.ports.RefundRequestsOnly {
			out = append(out, "refund_confirm")
		}
	}
	if s.ports.Credentials != nil {
		out = append(out, "revoke_request", "revoke_retire", "revoke_case")
		if s.ports.Credentials.provisioner != nil {
			out = append(out, "revoke_reissue")
		}
		if s.ports.Counter != nil {
			out = append(out, "revoke_counter")
		}
	}
	return out
}
func validOperation(c OwnerOperationCommand) bool {
	if !validCatalogID(c.ID) || !safeEvidenceRef.MatchString(c.Reason) {
		return false
	}
	// Reject unused fields rather than retaining misleading operator assertions.
	used := OwnerOperationCommand{ID: c.ID, Action: c.Action, Reason: c.Reason}
	switch c.Action {
	case "sales_change":
		used.Scope = c.Scope
		used.Mode = c.Mode
		used.Revision = c.Revision
		if !salesScope(c.Scope) || (c.Mode != "open" && c.Mode != "paused") || c.Revision < 1 {
			return false
		}
	default:
		if !validCatalogID(c.OwnerID) {
			return false
		}
		used.OwnerID = c.OwnerID
		switch c.Action {
		case "refund_compensate":
			if !validCatalogID(c.OrderID) || !validCatalogID(c.RefundEventID) || c.UnusedBytes < 0 || c.Revision < 1 {
				return false
			}
			used.OrderID, used.RefundEventID, used.UnusedBytes, used.Revision = c.OrderID, c.RefundEventID, c.UnusedBytes, c.Revision
		case "resolve_invoice", "resolve_no_charge", "refund_request", "refund_confirm":
			if !validCatalogID(c.OrderID) || !validCatalogID(c.AttemptID) || !safeEvidenceRef.MatchString(c.Reference) {
				return false
			}
			used.OrderID = c.OrderID
			used.AttemptID = c.AttemptID
			used.Reference = c.Reference
			if c.Action == "refund_request" {
				if c.AmountMinor <= 0 || c.AmountMinor > 9007199254740991 {
					return false
				}
				used.AmountMinor = c.AmountMinor
			}
			if c.Action == "refund_confirm" {
				if !validCatalogID(c.RequestID) {
					return false
				}
				used.RequestID = c.RequestID
			}
		case "retry_paid":
			if !validCatalogID(c.OrderID) {
				return false
			}
			used.OrderID = c.OrderID
		case "retry_projection":
			if !validCatalogID(c.IdentityID) {
				return false
			}
			used.IdentityID = c.IdentityID
		case "resolve_native_unknown":
			if !validCatalogID(c.IdentityID) || !validCatalogID(c.AttemptID) || c.Revision < 1 || c.Confirmation != "T092_STOCK_OBSERVATION_ACCEPTED" {
				return false
			}
			used.IdentityID, used.AttemptID, used.Revision, used.Confirmation = c.IdentityID, c.AttemptID, c.Revision, c.Confirmation
		case "revoke_request":
			if c.Revision < 1 {
				return false
			}
			used.Revision = c.Revision
		case "revoke_retire", "revoke_reissue", "revoke_case", "revoke_counter":
			if !validCatalogID(c.RevokeID) {
				return false
			}
			used.RevokeID = c.RevokeID
			if c.Action == "revoke_counter" {
				if !safeEvidenceRef.MatchString(c.Reference) {
					return false
				}
				used.Reference = c.Reference
			}
		default:
			return false
		}
	}
	return used == c
}

// Transaction-bound authorization and a durable exact command receipt. Used
// inside the allocator transaction for paid retry, so auth/audit failure rolls
// back any right/job/projection change, including duplicate allocation paths.
func (s *OwnerOperations) auditCommand(ctx context.Context, tx *sql.Tx, c OwnerOperationCommand, now time.Time) error {
	p, err := s.sales.authorize(ctx, tx, now)
	if err != nil {
		return err
	}
	if err = salesKnownRecovery(ctx, tx); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "owner-operation:"+c.ID); err != nil {
		return err
	}
	var raw []byte
	var who, action, reason string
	err = tx.QueryRowContext(ctx, `SELECT safe_diff,actor,action,reason FROM admin_audit WHERE id=$1`, c.ID).Scan(&raw, &who, &action, &reason)
	if err == nil {
		var old OwnerOperationCommand
		if action != "owner_operation_requested" || who != p.ID || reason != c.Reason || json.Unmarshal(raw, &old) != nil || old != c {
			return ErrResolutionConflict
		}
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	return refundAudit(ctx, tx, c.ID, p.ID, c.Reason, "owner_operation_requested", c, now)
}
func (s *OwnerOperations) recordCommand(ctx context.Context, c OwnerOperationCommand) error {
	tx, _, _, now, err := s.reads.a.begin(ctx, c.OwnerID)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.auditCommand(ctx, tx, c, now); err != nil {
		return err
	}
	return tx.Commit()
}

// Attempt binding is reconstructed from the server journal after current owner
// authorization, never accepted from browser merchant/hash/context fields.
func (s *OwnerOperations) attempt(ctx context.Context, c OwnerOperationCommand) (AttemptCommand, error) {
	var out AttemptCommand
	tx, err := s.sales.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = s.sales.authorize(ctx, tx, s.sales.now().UTC()); err != nil {
		return out, err
	}
	a, err := scanAttempt(tx.QueryRowContext(ctx, attemptSelect+` WHERE id=$1 AND order_id=$2 AND user_id=$3`, c.AttemptID, c.OrderID, c.OwnerID))
	if err != nil {
		return out, err
	}
	return a.AttemptCommand, tx.Commit()
}
func (s *OwnerOperations) Execute(ctx context.Context, c OwnerOperationCommand) (OwnerOperationResult, error) {
	out := OwnerOperationResult{ID: c.ID, Action: c.Action, State: "requested"}
	if actor.FromContext(ctx).Authorize(actor.Owner, "") != nil {
		return out, actor.ErrForbidden
	}
	if !validOperation(c) {
		return out, orderdraft.ErrInvalid
	}
	enabled := false
	for _, a := range s.actions() {
		if a == c.Action {
			enabled = true
		}
	}
	if !enabled {
		return out, ErrOperationUnavailable
	}
	switch c.Action {
	case "refund_compensate":
		// Persist the exact explicit owner decision before any source mutation.
		// The store rechecks its binding/revision/current authority in its own TX.
		tx, _, revision, now, err := s.reads.a.begin(ctx, c.OwnerID)
		if err != nil {
			return out, err
		}
		defer tx.Rollback()
		if revision != c.Revision {
			return out, ErrAllocationResolution
		}
		if err = s.auditCommand(ctx, tx, c, now); err != nil {
			return out, err
		}
		if err = tx.Commit(); err != nil {
			return out, err
		}
		_, err = s.ports.RefundBenefits.Apply(ctx, RefundBenefitCommand{OwnerID: c.OwnerID, OrderID: c.OrderID, RefundEventID: c.RefundEventID, Reason: c.Reason, UnusedBytes: c.UnusedBytes, ResolutionRef: c.ID})
		if err == nil {
			out.State = "rights_committed"
		}
		return out, err
	case "sales_change":
		_, err := s.sales.Change(ctx, SalesChange{ID: c.ID, Scope: c.Scope, Mode: c.Mode, Reason: c.Reason, ExpectedRevision: c.Revision})
		if err == nil {
			out.State = "policy_committed"
		}
		return out, err
	case "resolve_invoice", "resolve_no_charge", "refund_request", "refund_confirm":
		a, err := s.attempt(ctx, c)
		if err != nil {
			return out, err
		}
		switch c.Action {
		case "resolve_invoice", "resolve_no_charge":
			action := "attach_invoice"
			if c.Action == "resolve_no_charge" {
				action = "no_charge"
			}
			resolved, resolveErr := s.ports.Resolver.Resolve(ctx, AttemptResolutionCommand{ID: c.ID, Action: action, Reason: c.Reason, EvidenceRef: c.Reference, Attempt: a})
			err = resolveErr
			if err == nil {
				out.State = "resolved"
				if resolved.LinkedWithoutURL {
					out.State = "linked_no_url"
				}
			}
		case "refund_request":
			_, err = s.ports.Refunds.Request(ctx, RefundRequestCommand{ID: c.ID, Reason: c.Reason, Reference: c.Reference, Attempt: a, AmountMinor: c.AmountMinor})
		case "refund_confirm":
			_, err = s.ports.Refunds.Confirm(ctx, RefundConfirmCommand{ID: c.ID, RequestID: c.RequestID, Reason: c.Reason, ConfirmationRef: c.Reference, Attempt: a})
			if err == nil {
				out.State = "refund_recorded"
			}
		}
		return out, err
	case "retry_paid":
		// The order kind is immutable; the allocator rechecks paid/refund/source
		// invariants under its owner lock and enqueues its existing projections.
		var kind string
		tx, err := s.sales.db.BeginTx(ctx, nil)
		if err != nil {
			return out, err
		}
		if _, err = s.sales.authorize(ctx, tx, s.sales.now().UTC()); err == nil {
			err = tx.QueryRowContext(ctx, `SELECT kind FROM orders WHERE id=$1 AND user_id=$2`, c.OrderID, c.OwnerID).Scan(&kind)
		}
		tx.Rollback()
		if err != nil {
			return out, err
		}
		guard := func(tx *sql.Tx, now time.Time) error { return s.auditCommand(ctx, tx, c, now) }
		switch kind {
		case "ordinary_period":
			_, err = s.reads.a.allocatePaid(ctx, c.OrderID, c.OwnerID, guard)
		case "device_extension":
			_, err = s.reads.a.applyAddon(ctx, c.OrderID, c.OwnerID, guard)
		case "bypass_pack":
			if s.reads.a.quota == nil {
				return out, ErrOperationUnavailable
			}
			_, err = s.reads.a.quota.grantPaid(ctx, c.OrderID, c.OwnerID, guard)
		default:
			err = orderdraft.ErrInvalid
		}
		return out, err
	case "retry_projection":
		tx, _, _, now, err := s.reads.a.begin(ctx, c.OwnerID)
		if err != nil {
			return out, err
		}
		defer tx.Rollback()
		if err = s.auditCommand(ctx, tx, c, now); err != nil {
			return out, err
		}
		result, err := tx.ExecContext(ctx, `UPDATE vpn_projection p SET next_attempt_at=LEAST(next_attempt_at,$3) FROM remote_identities r WHERE r.id=p.identity_id AND r.id=$1 AND r.user_id=$2`, c.IdentityID, c.OwnerID, now)
		if err != nil {
			return out, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return out, err
		}
		if n != 1 {
			return out, ErrVPNStale
		}
		return out, tx.Commit()
	case "revoke_request":
		err := s.ports.Credentials.Request(ctx, CredentialCommand{ID: c.ID, OwnerID: c.OwnerID, Reason: c.Reason, ExpectedRevision: c.Revision})
		return out, err
	case "resolve_native_unknown":
		if err := s.recordCommand(ctx, c); err != nil {
			return out, err
		}
		resolved, err := s.ports.NativeQueue.ResolveUnknownWithCurrentObservation(ctx, c.OwnerID, c.IdentityID, c.AttemptID, c.Revision)
		if err != nil {
			return out, err
		}
		out.State = "stock_observation_recorded"
		out.StockResolution = &resolved
		return out, nil
	default:
		if c.Action != "revoke_case" {
			if err := s.recordCommand(ctx, c); err != nil {
				return out, err
			}
		}
		var err error
		switch c.Action {
		case "revoke_retire":
			err = s.ports.Credentials.Retire(ctx, c.OwnerID, c.RevokeID)
		case "revoke_reissue":
			err = s.ports.Credentials.Reissue(ctx, c.OwnerID, c.RevokeID)
		case "revoke_counter":
			// Check target/current credential authority BEFORE telemetry lookup; store
			// checks again at the atomic counter-binding commit after the remote read.
			if _, err = s.ports.Credentials.Case(ctx, c.OwnerID, c.RevokeID); err == nil {
				var fact QuotaObservation
				fact, err = s.ports.Counter.ResolveReissueCounter(ctx, c.OwnerID, c.RevokeID, c.Reference)
				if err == nil {
					err = s.ports.Credentials.RebindCounter(ctx, c.OwnerID, c.RevokeID, fact)
				} else if errors.Is(err, errCredentialCounterBound) {
					err = nil
				}
			}
		}
		if err != nil {
			return out, err
		}
		state, e := s.ports.Credentials.Case(ctx, c.OwnerID, c.RevokeID)
		if e != nil {
			return out, e
		}
		out.Case = &state
		out.State = state.State
		return out, nil
	}
}
