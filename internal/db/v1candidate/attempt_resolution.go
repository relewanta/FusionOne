package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
)

var ErrResolutionProof = errors.New("attempt_resolution_proof_required")
var ErrResolutionConflict = errors.New("attempt_resolution_command_conflict")

// Client command contains references only, never an invoice URL, verified flag
// or asserted amount/no-charge fact. Evidence is obtained independently.
type AttemptResolutionCommand struct {
	ID, Action, Reason, EvidenceRef string
	Attempt                         AttemptCommand
}
type AttemptResolutionResult struct {
	ID, AttemptID, OrderID, Action, ExternalTx string
	Duplicate                                  bool
	LinkedWithoutURL                           bool
}

// Private ExactStatus can only originate from the authenticated exact provider
// adapter. PayURL must independently come from its trusted invoice/registry
// channel, not be copied from the public operator request. Missing provider
// capability is unresolved, never inferred from timeout, HTTP400 or no GET row.
type AttemptResolutionEvidence struct {
	Reference, PayURL string
	Status            payment.ExactStatus
	NoCharge          *NoChargeFact
}

func (AttemptResolutionEvidence) String() string   { return "[private resolution evidence]" }
func (AttemptResolutionEvidence) GoString() string { return "[private resolution evidence]" }

type AttemptResolutionAuthority interface {
	AuthorizeResolution(context.Context, *sql.Tx, actor.Principal, time.Time) error
}
type AttemptEvidenceResolver interface {
	ResolveAttemptEvidence(context.Context, AttemptRecord, string) (AttemptResolutionEvidence, error)
}
type AttemptResolver struct {
	journal         *AttemptJournal
	guard           *recovery.Guard
	authority       AttemptResolutionAuthority
	evidence        AttemptEvidenceResolver
	snapshotRestore bool
}

// NewSnapshotAttemptResolver uses the database transaction as the durable
// record, matching snapshot checkout's explicitly accepted recovery model.
func NewSnapshotAttemptResolver(j *AttemptJournal, a AttemptResolutionAuthority, e AttemptEvidenceResolver) (*AttemptResolver, error) {
	if j == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &AttemptResolver{journal: j, authority: a, evidence: e, snapshotRestore: true}, nil
}

func NewAttemptResolver(j *AttemptJournal, g *recovery.Guard, a AttemptResolutionAuthority, e AttemptEvidenceResolver) (*AttemptResolver, error) {
	if j == nil || g == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &AttemptResolver{journal: j, guard: g, authority: a, evidence: e}, nil
}
func (s *AttemptResolver) authorize(ctx context.Context, tx *sql.Tx) (actor.Principal, error) {
	p := actor.FromContext(ctx)
	if p.Authorize(actor.Owner, "") != nil || s.authority == nil {
		return p, actor.ErrForbidden
	}
	if err := s.authority.AuthorizeResolution(ctx, tx, p, s.journal.drafts.now().UTC()); err != nil {
		return p, actor.ErrForbidden
	}
	return p, nil
}

type resolutionAudit struct {
	Command AttemptResolutionCommand
	Result  AttemptResolutionResult
}

func resolutionReplay(ctx context.Context, tx *sql.Tx, c AttemptResolutionCommand, p actor.Principal) (AttemptResolutionResult, bool, error) {
	var raw []byte
	var action, by, reason string
	err := tx.QueryRowContext(ctx, `SELECT safe_diff,action,actor,reason FROM admin_audit WHERE id=$1`, c.ID).Scan(&raw, &action, &by, &reason)
	if err == sql.ErrNoRows {
		return AttemptResolutionResult{}, false, nil
	}
	if err != nil {
		return AttemptResolutionResult{}, false, err
	}
	var saved resolutionAudit
	if action != "attempt_resolved" || by != p.ID || reason != c.Reason || json.Unmarshal(raw, &saved) != nil || saved.Command != c {
		return AttemptResolutionResult{}, false, ErrResolutionConflict
	}
	saved.Result.Duplicate = true
	return saved.Result, true, nil
}
func (s *AttemptResolver) Resolve(ctx context.Context, c AttemptResolutionCommand) (AttemptResolutionResult, error) {
	var result AttemptResolutionResult
	var previous AttemptRecord
	var done bool
	if !validCatalogID(c.ID) || !validAttemptCommand(c.Attempt) || (c.Action != "attach_invoice" && c.Action != "no_charge") || !safeEvidenceRef.MatchString(c.Reason) || !safeEvidenceRef.MatchString(c.EvidenceRef) {
		return result, orderdraft.ErrInvalid
	}
	// Current authorization and replay before remote work. Rechecked at commit
	// after the RPC, under the same owner/order/attempt locks as payment settlement.
	err := s.journal.locked(ctx, c.Attempt, func(tx *sql.Tx, a AttemptRecord) error {
		p, err := s.authorize(ctx, tx)
		if err != nil {
			return err
		}
		result, done, err = resolutionReplay(ctx, tx, c, p)
		if err != nil || done {
			return err
		}
		if a.State != "creating" && a.State != "unknown" {
			return ErrAttemptResolution
		}
		previous = a
		return nil
	})
	if err != nil || done {
		return result, err
	}
	if s.evidence == nil {
		return result, ErrResolutionProof
	}
	call, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	proof, err := s.evidence.ResolveAttemptEvidence(call, previous, c.EvidenceRef)
	if err != nil {
		return result, err
	}
	if proof.Reference != c.EvidenceRef {
		return result, ErrResolutionProof
	}
	var invoice recovery.Invoice
	var verifiedTransaction string
	var linkedWithoutURL bool
	if c.Action == "no_charge" {
		if proof.NoCharge == nil || proof.PayURL != "" || proof.Status.State() != "unverified" || !factMatches(previous, *proof.NoCharge) || proof.NoCharge.Reference != proof.Reference {
			return result, ErrNoChargeProof
		}
	} else {
		if proof.NoCharge != nil || (proof.Status.State() != "PENDING" && proof.Status.State() != "CONFIRMED") {
			return result, ErrResolutionProof
		}
		expected, merchant, transaction, err := proof.Status.Values()
		if err != nil || expected != exactAttemptContext(previous) || merchant != previous.Merchant {
			return result, ErrAttemptScope
		}
		verifiedTransaction = transaction
		linkedWithoutURL = proof.PayURL == ""
		if !linkedWithoutURL {
			invoice, err = proof.Status.Invoice(proof.PayURL)
			if err != nil {
				return result, ErrResolutionProof
			}
		}
		// Resolve never invokes create. In vault mode a durable supplement precedes
		// SQL attachment; snapshot mode uses the accepted database recovery model.
		if !s.snapshotRestore && linkedWithoutURL {
			err = s.guard.Observe(call, previous.Prepared, recoveryAttempt(previous), verifiedTransaction)
			if err != nil {
				return result, err
			}
		} else if !s.snapshotRestore {
			invoice, err = s.guard.Resolve(call, previous.Prepared, recoveryAttempt(previous), func(context.Context, recovery.Attempt) (recovery.Invoice, error) { return invoice, nil })
			if err != nil {
				return result, err
			}
		}
	}
	err = s.journal.locked(ctx, c.Attempt, func(tx *sql.Tx, a AttemptRecord) error {
		p, err := s.authorize(ctx, tx)
		if err != nil {
			return err
		}
		var duplicate bool
		result, duplicate, err = resolutionReplay(ctx, tx, c, p)
		if err != nil || duplicate {
			return err
		}
		if a.State != "creating" && a.State != "unknown" {
			// A different, equally authoritative command may already have attached the
			// same immutable invoice/no-charge fact. Existing journal checks reject any
			// conflicting transaction, terminal payment or changed terms below.
			if c.Action == "attach_invoice" && a.ExternalTx == "" {
				return ErrAttemptResolution
			}
		}
		if c.Action == "no_charge" {
			err = s.journal.markRejectedLocked(ctx, tx, a, *proof.NoCharge)
		} else if linkedWithoutURL {
			if a.ExternalTx != "" && a.ExternalTx != verifiedTransaction {
				return ErrAttemptResolution
			}
			if a.State == "creating" || a.State == "unknown" {
				_, err = tx.ExecContext(ctx, `UPDATE payment_attempts SET state='unknown',external_tx=$2,provider_status='verified_id_no_url',last_checked_at=$3 WHERE id=$1`, a.ID, verifiedTransaction, s.journal.drafts.now())
				if err == nil {
					_, err = tx.ExecContext(ctx, `UPDATE orders SET status='unknown',allowed_actions=ARRAY['view','resolve'] WHERE id=$1 AND status IN ('creating','unknown')`, a.OrderID)
				}
			}
		} else {
			err = s.journal.recordCreatedLocked(ctx, tx, a, invoice)
		}
		if err != nil {
			return err
		}
		externalTx := invoice.ExternalTx
		if linkedWithoutURL {
			externalTx = verifiedTransaction
		}
		result = AttemptResolutionResult{ID: c.ID, AttemptID: a.ID, OrderID: a.OrderID, Action: c.Action, ExternalTx: externalTx, LinkedWithoutURL: linkedWithoutURL}
		raw, _ := json.Marshal(resolutionAudit{c, result})
		_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,$3,'attempt_resolved',$4,$5)`, c.ID, p.ID, c.Reason, string(raw), s.journal.drafts.now())
		return err
	})
	return result, err
}
