package v1candidate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

var ErrRefundAmount = errors.New("refund_amount_exceeds_paid")
var ErrRefundProof = errors.New("refund_confirmation_required")
var ErrRefundResolution = errors.New("refund_requires_resolution")

type RefundRequestCommand struct {
	ID, Reason, Reference string
	Attempt               AttemptCommand
	AmountMinor           int64
}
type RefundConfirmCommand struct {
	ID, RequestID, Reason, ConfirmationRef string
	Attempt                                AttemptCommand
}

// Trusted evidence resolver output only. Sending an email/request, a public
// DTO with Confirmed=true or CHARGEBACKED alone is not this external proof.
type RefundFact struct {
	EvidenceKind                                                                        string // empty: provider operation; full_transaction_status: authenticated total, not an operation ID
	Provider, Merchant, OrderID, OwnerID, Transaction, ExternalRef, Reference, Currency string
	AmountMinor                                                                         int64
	CompletedAt                                                                         time.Time
	Confirmed                                                                           bool
}
type RefundAuthority interface {
	AuthorizeRefund(context.Context, *sql.Tx, actor.Principal, time.Time) error
	VerifyRefund(context.Context, AttemptRecord, string) (RefundFact, error)
}
type RefundResult struct {
	RequestID, EventID, ObservationID string
	AmountMinor                       int64
	Duplicate                         bool
}
type RefundStore struct {
	journal   *AttemptJournal
	authority RefundAuthority
}

func NewRefundStore(j *AttemptJournal, a RefundAuthority) (*RefundStore, error) {
	if j == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &RefundStore{j, a}, nil
}
func (s *RefundStore) authorize(ctx context.Context, tx *sql.Tx) (actor.Principal, error) {
	p := actor.FromContext(ctx)
	if p.Authorize(actor.Owner, "") != nil || s.authority == nil {
		return p, actor.ErrForbidden
	}
	if err := s.authority.AuthorizeRefund(ctx, tx, p, s.journal.drafts.now().UTC()); err != nil {
		return p, actor.ErrForbidden
	}
	return p, nil
}
func refundPaid(ctx context.Context, tx *sql.Tx, a AttemptRecord) (string, int64, error) {
	var id string
	var amount int64
	err := tx.QueryRowContext(ctx, `SELECT id,amount_minor FROM financial_events WHERE order_id=$1 AND user_id=$2 AND attempt_id=$3 AND kind='paid' FOR UPDATE`, a.OrderID, a.OwnerID, a.ID).Scan(&id, &amount)
	if err == sql.ErrNoRows {
		return "", 0, ErrRefundResolution
	}
	return id, amount, err
}
func refundAudit(ctx context.Context, tx *sql.Tx, id, by, reason, action string, body any, now time.Time) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,$3,$4,$5,$6)`, id, by, reason, action, string(raw), now)
	return err
}
func refundReplay(ctx context.Context, tx *sql.Tx, id, by, action string, command any) (RefundResult, bool, error) {
	var raw []byte
	var savedActor, savedAction string
	err := tx.QueryRowContext(ctx, `SELECT safe_diff,actor,action FROM admin_audit WHERE id=$1`, id).Scan(&raw, &savedActor, &savedAction)
	if err == sql.ErrNoRows {
		return RefundResult{}, false, nil
	}
	if err != nil {
		return RefundResult{}, false, err
	}
	var saved struct {
		Command json.RawMessage
		Result  RefundResult
	}
	if err = json.Unmarshal(raw, &saved); err != nil {
		return RefundResult{}, false, ErrResolutionConflict
	}
	expected, _ := json.Marshal(command)
	// Compare JSON values: PostgreSQL jsonb canonicalizes whitespace/key order.
	var actual, desired any
	actualDecoder := json.NewDecoder(bytes.NewReader(saved.Command))
	actualDecoder.UseNumber()
	desiredDecoder := json.NewDecoder(bytes.NewReader(expected))
	desiredDecoder.UseNumber()
	if actualDecoder.Decode(&actual) != nil || desiredDecoder.Decode(&desired) != nil {
		return RefundResult{}, false, ErrResolutionConflict
	}
	actualJSON, _ := json.Marshal(actual)
	desiredJSON, _ := json.Marshal(desired)
	if by != savedActor || action != savedAction || string(actualJSON) != string(desiredJSON) {
		return RefundResult{}, false, ErrResolutionConflict
	}
	saved.Result.Duplicate = true
	return saved.Result, true, nil
}
func (s *RefundStore) Request(ctx context.Context, c RefundRequestCommand) (RefundResult, error) {
	var out RefundResult
	if !validCatalogID(c.ID) || !validAttemptCommand(c.Attempt) || !safeEvidenceRef.MatchString(c.Reason) || !safeEvidenceRef.MatchString(c.Reference) || c.AmountMinor <= 0 || c.AmountMinor > 9007199254740991 {
		return out, orderdraft.ErrInvalid
	}
	err := s.journal.locked(ctx, c.Attempt, func(tx *sql.Tx, a AttemptRecord) error {
		p, err := s.authorize(ctx, tx)
		if err != nil {
			return err
		}
		var replay bool
		out, replay, err = refundReplay(ctx, tx, c.ID, p.ID, "refund_requested", c)
		if err != nil || replay {
			return err
		}
		paidID, paid, err := refundPaid(ctx, tx, a)
		if err != nil {
			return err
		}
		var available bool
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount_minor),0)+$2::numeric<=$3 FROM refund_requests WHERE paid_event_id=$1 AND state IN ('requested','unknown','confirmed')`, paidID, c.AmountMinor, paid).Scan(&available)
		if err != nil {
			return err
		}
		if !available {
			return ErrRefundAmount
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO refund_requests(id,paid_event_id,order_id,user_id,amount_minor,request_ref,operator,reason,state) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'requested')`, c.ID, paidID, a.OrderID, a.OwnerID, c.AmountMinor, "refund-request:"+c.ID, p.ID, c.Reason)
		if err != nil {
			return err
		}
		out = RefundResult{RequestID: c.ID, AmountMinor: c.AmountMinor}
		return refundAudit(ctx, tx, c.ID, p.ID, c.Reason, "refund_requested", struct {
			Command RefundRequestCommand
			Result  RefundResult
		}{c, out}, s.journal.drafts.now())
	})
	return out, err
}
func refundSource(f RefundFact) string {
	key := []string{f.Provider, f.Merchant, f.ExternalRef}
	if f.EvidenceKind != "" {
		key = append(key, f.EvidenceKind)
	}
	raw, _ := json.Marshal(key)
	h := sha256.Sum256(raw)
	return "refund:" + hex.EncodeToString(h[:])
}
func (s *RefundStore) Confirm(ctx context.Context, c RefundConfirmCommand) (RefundResult, error) {
	var out RefundResult
	var previous AttemptRecord
	var replay bool
	if !validCatalogID(c.ID) || !validCatalogID(c.RequestID) || !validAttemptCommand(c.Attempt) || !safeEvidenceRef.MatchString(c.Reason) || !safeEvidenceRef.MatchString(c.ConfirmationRef) {
		return out, orderdraft.ErrInvalid
	}
	err := s.journal.locked(ctx, c.Attempt, func(tx *sql.Tx, a AttemptRecord) error {
		p, err := s.authorize(ctx, tx)
		if err != nil {
			return err
		}
		out, replay, err = refundReplay(ctx, tx, c.ID, p.ID, "refund_confirmed", c)
		if err != nil || replay {
			return err
		}
		previous = a
		return nil
	})
	if err != nil || replay {
		return out, err
	}
	lookup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	fact, err := s.authority.VerifyRefund(lookup, previous, c.ConfirmationRef)
	if err != nil {
		return out, err
	}
	q := previous.Prepared.UnverifiedServerContext()
	now := s.journal.drafts.now().UTC().Truncate(time.Microsecond)
	if !fact.Confirmed || fact.Reference != c.ConfirmationRef || !safeEvidenceRef.MatchString(fact.ExternalRef) || fact.AmountMinor <= 0 || fact.AmountMinor > 9007199254740991 || fact.Provider != previous.Provider || fact.Merchant != previous.Merchant || fact.OrderID != previous.OrderID || fact.OwnerID != previous.OwnerID || fact.Transaction == "" || fact.Transaction != previous.ExternalTx || fact.Currency != q.Currency || fact.CompletedAt.After(now) {
		return out, ErrRefundProof
	}
	if !fact.CompletedAt.IsZero() {
		if fact.CompletedAt.Nanosecond()%1000 != 0 {
			return out, ErrRefundProof
		}
		fact.CompletedAt = fact.CompletedAt.UTC().Truncate(time.Microsecond)
	}
	source := refundSource(fact)
	observationID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:refund-observation:"+source)).String()
	firstConfirmed := now
	// Persist the verified external fact BEFORE checking internal reservation,
	// remaining paid amount or benefit policy. A conflict retains evidence.
	err = s.journal.locked(ctx, c.Attempt, func(tx *sql.Tx, _ AttemptRecord) error {
		p, err := s.authorize(ctx, tx)
		if err != nil {
			return err
		}
		var raw []byte
		err = tx.QueryRowContext(ctx, `SELECT safe_diff,occurred_at FROM admin_audit WHERE id=$1 AND action='refund_observed'`, observationID).Scan(&raw, &firstConfirmed)
		if err == nil {
			var old RefundFact
			if json.Unmarshal(raw, &old) != nil {
				return ErrRefundProof
			}
			old.Reference = fact.Reference
			if old != fact {
				return ErrResolutionConflict
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		firstConfirmed = now
		return refundAudit(ctx, tx, observationID, p.ID, c.Reason, "refund_observed", fact, now)
	})
	if err != nil {
		return out, err
	}
	if firstConfirmed.IsZero() || firstConfirmed.After(now) {
		return out, ErrRefundProof
	}
	out.ObservationID = observationID
	err = s.journal.locked(ctx, c.Attempt, func(tx *sql.Tx, a AttemptRecord) error {
		p, err := s.authorize(ctx, tx)
		if err != nil {
			return err
		}
		var duplicate bool
		var existing RefundResult
		existing, duplicate, err = refundReplay(ctx, tx, c.ID, p.ID, "refund_confirmed", c)
		if err != nil {
			return err
		}
		if duplicate {
			out = existing
			return nil
		}
		paidID, paid, err := refundPaid(ctx, tx, a)
		if err != nil {
			return err
		}
		var requested int64
		var state string
		var external sql.NullString
		err = tx.QueryRowContext(ctx, `SELECT amount_minor,state,external_ref FROM refund_requests WHERE id=$1 AND paid_event_id=$2 AND order_id=$3 AND user_id=$4 FOR UPDATE`, c.RequestID, paidID, a.OrderID, a.OwnerID).Scan(&requested, &state, &external)
		if err == sql.ErrNoRows {
			return ErrRefundResolution
		}
		if err != nil {
			return err
		}
		if requested != fact.AmountMinor || (external.Valid && external.String != source) {
			return ErrRefundResolution
		}
		var eventID string
		var eventAmount int64
		err = tx.QueryRowContext(ctx, `SELECT id,amount_minor FROM financial_events WHERE source_ref=$1 AND kind='refund' AND order_id=$2 AND user_id=$3`, source, a.OrderID, a.OwnerID).Scan(&eventID, &eventAmount)
		if err == nil {
			if eventAmount != fact.AmountMinor || state != "confirmed" {
				return ErrRefundResolution
			}
			out = RefundResult{c.RequestID, eventID, observationID, eventAmount, true}
		} else {
			if err != sql.ErrNoRows {
				return err
			}
			if state != "requested" && state != "unknown" {
				return ErrRefundResolution
			}
			var bounded bool
			err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount_minor),0)+$2::numeric<=$3 FROM financial_events WHERE order_id=$1 AND kind='refund'`, a.OrderID, fact.AmountMinor, paid).Scan(&bounded)
			if err != nil {
				return err
			}
			if !bounded {
				return ErrRefundAmount
			}
			eventID = uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:refund-event:"+source)).String()
			raw, _ := json.Marshal(map[string]any{"confirmation": fact, "observation_id": observationID, "request_id": c.RequestID})
			var providerTime any
			if !fact.CompletedAt.IsZero() {
				providerTime = fact.CompletedAt
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,refund_confirmed_at,received_at,applied_at) VALUES($1,$2,$3,$4,'refund',$5,$6,$7,$8,$9,$10,$11,$12,$12)`, eventID, a.OrderID, a.OwnerID, a.ID, fact.AmountMinor, fact.Currency, source, string(raw), p.ID, providerTime, firstConfirmed, now)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE refund_requests SET state='confirmed',external_ref=$2 WHERE id=$1`, c.RequestID, source)
			if err != nil {
				return err
			}
			// Money is factual; entitlement reversal is the distinct T038 use case.
			_, err = tx.ExecContext(ctx, `UPDATE orders SET status='resolution_required',allowed_actions=ARRAY['view','resolve','refund_request'] WHERE id=$1 AND status<>'refunded'`, a.OrderID)
			if err != nil {
				return err
			}
			out = RefundResult{c.RequestID, eventID, observationID, fact.AmountMinor, false}
		}
		return refundAudit(ctx, tx, c.ID, p.ID, c.Reason, "refund_confirmed", struct {
			Command RefundConfirmCommand
			Result  RefundResult
		}{c, out}, now)
	})
	return out, err
}
