package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"strings"

	"github.com/google/uuid"
)

// This is a trusted server command. It grants no role, budget, marketing launch
// approval or refund confirmation by itself; the separate authority must verify
// those actual facts, current membership/session and source ownership.
type QuotaChange struct {
	ID, OwnerID, GrantID, SourceKind, SourceRef, Actor, Reason, EvidenceRef string
	Bytes                                                                   int64
}
type QuotaAdjustment struct {
	CommandID, GrantID string
	Bytes              int64
}
type QuotaChangeAuthority interface {
	AuthorizeQuotaChange(context.Context, int64, QuotaChange) error
}

func (s *QuotaStore) SetChangeAuthority(a QuotaChangeAuthority) { s.changes = a }

func (s *QuotaStore) ChangeUnused(ctx context.Context, c QuotaChange) (QuotaAdjustment, error) {
	if s.changes == nil || !validCatalogID(c.ID) || !validCatalogID(c.OwnerID) || c.Bytes == 0 || c.Bytes == math.MinInt64 || !safeEvidenceRef.MatchString(c.SourceRef) || !safeEvidenceRef.MatchString(c.EvidenceRef) || strings.TrimSpace(c.Actor) == "" || strings.TrimSpace(c.Reason) == "" || len(c.Actor) > 128 || len(c.Reason) > 128 {
		return QuotaAdjustment{}, ErrCounterProof
	}
	if (c.Bytes > 0 && (c.SourceKind != "operator" && c.SourceKind != "trial" || c.GrantID != "")) || (c.Bytes < 0 && (c.SourceKind != "unused_correction" || !validCatalogID(c.GrantID))) {
		return QuotaAdjustment{}, ErrQuotaLedger
	}
	tx, state, revision, now, err := s.a.begin(ctx, c.OwnerID)
	if err != nil {
		return QuotaAdjustment{}, err
	}
	defer tx.Rollback()
	if err = s.changes.AuthorizeQuotaChange(ctx, revision, c); err != nil {
		return QuotaAdjustment{}, ErrCounterProof
	}
	var old QuotaAdjustment
	var owner, actor, reason, sourceKind, sourceRef, evidenceRef string
	err = tx.QueryRowContext(ctx, `SELECT command_id,grant_id,signed_bytes,user_id,actor,reason,evidence->>'source_kind',evidence->>'source_ref',evidence->>'reference' FROM traffic_adjustments WHERE command_id=$1 OR (user_id=$2 AND evidence->>'source_kind'=$3 AND evidence->>'source_ref'=$4) ORDER BY (command_id=$1) DESC,command_id LIMIT 1`, c.ID, c.OwnerID, c.SourceKind, c.SourceRef).Scan(&old.CommandID, &old.GrantID, &old.Bytes, &owner, &actor, &reason, &sourceKind, &sourceRef, &evidenceRef)
	if err == nil {
		if owner != c.OwnerID || old.Bytes != c.Bytes || actor != c.Actor || reason != c.Reason || sourceKind != c.SourceKind || sourceRef != c.SourceRef || evidenceRef != c.EvidenceRef || (c.Bytes < 0 && old.GrantID != c.GrantID) {
			return old, ErrQuotaLedger
		}
		return old, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return old, err
	}
	var hold bool
	err = tx.QueryRowContext(ctx, `SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&hold)
	if err != nil && err != sql.ErrNoRows {
		return old, err
	}
	if hold {
		return old, ErrQuotaBarrier
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO bypass_accounts(user_id,credited_bytes,billable_used_bytes,raw_highwater,counter_offset,counter_epoch,quota_generation,applied_state) VALUES($1,0,0,0,0,1,0,'paused') ON CONFLICT(user_id) DO NOTHING`, c.OwnerID)
	if err != nil {
		return old, err
	}
	counter, err := readCounter(ctx, tx, c.OwnerID)
	if err != nil {
		return old, err
	}
	if !counter.Closed {
		return old, ErrQuotaBarrier
	}
	grantID := c.GrantID
	if c.Bytes > 0 {
		if state != "enabled" {
			return old, ErrAllocationResolution
		}
		counter, err = counter.Credit(c.Bytes)
		if err != nil {
			return old, err
		}
		grantID = uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:allowed-quota:"+c.SourceKind+":"+c.SourceRef)).String()
		_, err = tx.ExecContext(ctx, `INSERT INTO bypass_grants(id,user_id,source_kind,source_ref,credited_bytes,allocated_used_bytes,refunded_unused_bytes,actor,reason,granted_at) VALUES($1,$2,$3,$4,$5,0,0,$6,$7,$8)`, grantID, c.OwnerID, c.SourceKind, c.SourceRef, c.Bytes, c.Actor, c.Reason, now)
		if err != nil {
			return old, err
		}
	} else {
		remove := -c.Bytes
		var unused int64
		if err = tx.QueryRowContext(ctx, `SELECT credited_bytes-allocated_used_bytes-refunded_unused_bytes FROM bypass_grants WHERE id=$1 AND user_id=$2 FOR UPDATE`, grantID, c.OwnerID).Scan(&unused); err != nil {
			return old, err
		}
		remaining, err := counter.Remaining()
		if err != nil {
			return old, err
		}
		if remove > unused || remove > remaining {
			return old, ErrQuotaLedger
		}
		_, err = tx.ExecContext(ctx, `UPDATE bypass_grants SET refunded_unused_bytes=refunded_unused_bytes+$2 WHERE id=$1`, grantID, remove)
		if err != nil {
			return old, err
		}
		counter.Credited -= remove
	}
	raw, _ := json.Marshal(map[string]string{"source_kind": c.SourceKind, "source_ref": c.SourceRef, "reference": c.EvidenceRef})
	_, err = tx.ExecContext(ctx, `INSERT INTO traffic_adjustments(command_id,grant_id,user_id,signed_bytes,actor,reason,evidence,applied_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, c.ID, grantID, c.OwnerID, c.Bytes, c.Actor, c.Reason, string(raw), now)
	if err != nil {
		return old, err
	}
	if err = writeCounter(ctx, tx, c.OwnerID, counter); err != nil {
		return old, err
	}
	if _, err = s.a.refresh(ctx, tx, c.OwnerID, state, now); err != nil {
		return old, err
	}
	return QuotaAdjustment{c.ID, grantID, c.Bytes}, tx.Commit()
}
