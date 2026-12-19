package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

// Trusted operator/worker command. Positive UnusedBytes requires an explicitly
// approved source-specific resolution, verified by the server authority. It is
// not a price-to-bytes conversion or a client-selectable refund policy.
type RefundBenefitCommand struct {
	OwnerID, OrderID, RefundEventID, Reason, ResolutionRef string
	UnusedBytes                                            int64
}
type RefundBenefitAuthority interface {
	AuthorizeRefundBenefit(context.Context, *sql.Tx, actor.Principal, int64, RefundBenefitCommand, time.Time) error
}
type RefundBenefitResult struct {
	ReceiptID, State string
	RemovedBytes     int64
	Duplicate        bool
}
type RefundBenefits struct {
	a         *PeriodAllocator
	authority RefundBenefitAuthority
}

func NewRefundBenefits(a *PeriodAllocator, authority RefundBenefitAuthority) (*RefundBenefits, error) {
	if a == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &RefundBenefits{a, authority}, nil
}

func refundQuotaHeld(ctx context.Context, tx *sql.Tx, owner string) (bool, error) {
	var held bool
	// A financial fact alone never changes paid access. Only an authorized
	// operator's explicit withdrawal command can hold its unsettled source lot.
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bypass_grants g JOIN financial_events f ON f.order_id=g.source_order AND f.user_id=g.user_id AND f.kind='refund' JOIN admin_audit a ON a.action='refund_benefit_resolution' AND a.safe_diff->>'refund_event_id'=f.id::text AND a.safe_diff->>'order_id'=g.source_order::text AND a.safe_diff->>'code'='counter_barrier_required' WHERE g.user_id=$1 AND g.source_kind='paid' AND g.credited_bytes>g.allocated_used_bytes+g.refunded_unused_bytes)`, owner).Scan(&held)
	return held, err
}

func (s *RefundBenefits) Apply(ctx context.Context, c RefundBenefitCommand) (RefundBenefitResult, error) {
	var out RefundBenefitResult
	if !validCatalogID(c.OwnerID) || !validCatalogID(c.OrderID) || !validCatalogID(c.RefundEventID) || !safeEvidenceRef.MatchString(c.Reason) || c.UnusedBytes < 0 || (c.ResolutionRef != "" && !safeEvidenceRef.MatchString(c.ResolutionRef)) || (c.UnusedBytes > 0 && c.ResolutionRef == "") {
		return out, orderdraft.ErrInvalid
	}
	tx, state, revision, now, err := s.a.begin(ctx, c.OwnerID)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	p := actor.FromContext(ctx)
	if p.Authorize(actor.Owner, "") != nil || s.authority == nil {
		return out, actor.ErrForbidden
	}
	if err = s.authority.AuthorizeRefundBenefit(ctx, tx, p, revision, c, now); err != nil {
		return out, err
	}
	if err = salesKnownRecovery(ctx, tx); err != nil {
		return out, err
	}
	d, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2 FOR UPDATE`, c.OrderID, c.OwnerID))
	if err != nil {
		return out, err
	}
	receipt := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:refund-benefit:"+c.RefundEventID)).String()
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1 AND action='refund_benefit_applied'`, receipt).Scan(&raw)
	if err == nil {
		var old struct {
			Command RefundBenefitCommand
			Result  RefundBenefitResult
		}
		if json.Unmarshal(raw, &old) != nil || old.Command != c {
			return out, ErrResolutionConflict
		}
		old.Result.Duplicate = true
		return old.Result, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return out, err
	}
	var paid, refunded int64
	var bound bool
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount_minor) FILTER(WHERE kind='paid'),0),COALESCE(sum(amount_minor) FILTER(WHERE kind='refund'),0),EXISTS(SELECT 1 FROM financial_events WHERE id=$3 AND order_id=$1 AND user_id=$2 AND kind='refund') FROM financial_events WHERE order_id=$1 AND user_id=$2`, c.OrderID, c.OwnerID, c.RefundEventID).Scan(&paid, &refunded, &bound)
	if err != nil {
		return out, err
	}
	if !bound || paid != d.Quote.Snapshot().AmountMinor || refunded <= 0 || refunded > paid {
		return out, ErrRefundProof
	}
	// Unknown/used/partial cases retain one durable resolution. They never erase
	// the factual money event or choose another customer's/source's rights.
	resolve := func(code string) (RefundBenefitResult, error) {
		id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:refund-benefit-case:"+c.RefundEventID+":"+code)).String()
		body, _ := json.Marshal(map[string]any{"order_id": c.OrderID, "refund_event_id": c.RefundEventID, "code": code})
		_, e := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,$3,'refund_benefit_resolution',$4,$5) ON CONFLICT(id) DO NOTHING`, id, p.ID, c.Reason, string(body), now)
		if e != nil {
			return out, e
		}
		_, e = tx.ExecContext(ctx, `UPDATE orders SET status='resolution_required',allowed_actions=ARRAY['view','resolve','refund_request'] WHERE id=$1 AND status<>'refunded'`, c.OrderID)
		if e != nil {
			return out, e
		}
		if e = tx.Commit(); e != nil {
			return out, e
		}
		return RefundBenefitResult{ReceiptID: id, State: "resolution_required"}, ErrRefundResolution
	}
	full := refunded == paid
	kind := d.Quote.Snapshot().Kind
	out = RefundBenefitResult{ReceiptID: receipt, State: "compensated"}
	switch kind {
	case "ordinary_period":
		if !full || c.UnusedBytes != 0 {
			return resolve("partial_period")
		}
		var id, periodState string
		var applied sql.NullTime
		err = tx.QueryRowContext(ctx, `SELECT id,state,activation_confirmed_at FROM access_periods WHERE source_order=$1 AND user_id=$2 FOR UPDATE`, c.OrderID, c.OwnerID).Scan(&id, &periodState, &applied)
		if err != nil && err != sql.ErrNoRows {
			return out, err
		}
		if err == nil {
			if applied.Valid && periodState != "cancelled" {
				return resolve("used_period")
			}
			var dependents bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM device_extensions WHERE period_id=$1 AND state='active')`, id).Scan(&dependents)
			if err != nil {
				return out, err
			}
			if dependents {
				return resolve("period_has_paid_addons")
			}
			_, err = tx.ExecContext(ctx, `UPDATE access_periods SET state='cancelled',revision=revision+1 WHERE id=$1 AND state<>'cancelled'`, id)
			if err != nil {
				return out, err
			}
		}
	case "device_extension":
		if !full || c.UnusedBytes != 0 {
			return resolve("partial_addon")
		}
		var applied bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM fulfillment_jobs WHERE order_id=$1 AND state='applied')`, c.OrderID).Scan(&applied)
		if err != nil {
			return out, err
		}
		if applied {
			return resolve("used_addon")
		}
		_, err = tx.ExecContext(ctx, `UPDATE device_extensions SET state='revoked',revision=revision+1 WHERE source_order=$1 AND user_id=$2 AND state='active'`, c.OrderID, c.OwnerID)
		if err != nil {
			return out, err
		}
	case "bypass_pack":
		var grant string
		var credit, used, withdrawn int64
		err = tx.QueryRowContext(ctx, `SELECT id,credited_bytes,allocated_used_bytes,refunded_unused_bytes FROM bypass_grants WHERE source_order=$1 AND user_id=$2 FOR UPDATE`, c.OrderID, c.OwnerID).Scan(&grant, &credit, &used, &withdrawn)
		if err != nil && err != sql.ErrNoRows {
			return out, err
		}
		if err == sql.ErrNoRows {
			if !full {
				return resolve("partial_unallocated_pack")
			}
			break
		}
		remove := credit - used - withdrawn
		counter, e := readCounter(ctx, tx, c.OwnerID)
		if e != nil {
			return out, e
		}
		if remove > 0 && !counter.Closed {
			// Reuse the persistent close intent; no subtraction before terminal counters.
			if e = s.a.quotaCloseTx(ctx, tx, c.OwnerID, counter.Generation, now); e != nil {
				return out, e
			}
			if _, e = s.a.refresh(ctx, tx, c.OwnerID, state, now); e != nil {
				return out, e
			}
			return resolve("counter_barrier_required")
		}
		if c.UnusedBytes > 0 {
			if c.UnusedBytes != remove {
				return resolve("unused_quantity_changed")
			}
		} else if !full || used != 0 {
			return resolve("used_or_partial_pack")
		}
		if remove > 0 {
			remaining, e := counter.Remaining()
			if e != nil {
				return out, e
			}
			if remove > remaining {
				return out, ErrQuotaLedger
			}
			_, err = tx.ExecContext(ctx, `UPDATE bypass_grants SET refunded_unused_bytes=refunded_unused_bytes+$2 WHERE id=$1`, grant, remove)
			if err != nil {
				return out, err
			}
			counter.Credited -= remove
			evidence, _ := json.Marshal(map[string]string{"source_kind": "refund_unused", "source_ref": c.RefundEventID, "reference": c.ResolutionRef, "order_id": c.OrderID})
			_, err = tx.ExecContext(ctx, `INSERT INTO traffic_adjustments(command_id,grant_id,user_id,signed_bytes,actor,reason,evidence,applied_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, receipt, grant, c.OwnerID, -remove, p.ID, c.Reason, string(evidence), now)
			if err != nil {
				return out, err
			}
			if err = writeCounter(ctx, tx, c.OwnerID, counter); err != nil {
				return out, err
			}
			out.RemovedBytes = remove
		}
	default:
		return out, orderdraft.ErrInvalid
	}
	// Close only this source's fulfillment; other rights/usage/cash history remain.
	_, err = tx.ExecContext(ctx, `UPDATE fulfillment_jobs SET state='resolution_required',lease_token=NULL,lease_until=NULL,updated_at=$2 WHERE order_id=$1`, c.OrderID, now)
	if err != nil {
		return out, err
	}
	status := "resolution_required"
	if full {
		status = "refunded"
	}
	_, err = tx.ExecContext(ctx, `UPDATE orders SET status=$2,allowed_actions=ARRAY['view','resolve'] WHERE id=$1`, c.OrderID, status)
	if err != nil {
		return out, err
	}
	if _, err = s.a.refresh(ctx, tx, c.OwnerID, state, now); err != nil {
		return out, err
	}
	if err = refundAudit(ctx, tx, receipt, p.ID, c.Reason, "refund_benefit_applied", struct {
		Command RefundBenefitCommand
		Result  RefundBenefitResult
	}{c, out}, now); err != nil {
		return out, err
	}
	return out, tx.Commit()
}
