package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

// OwnerOperations reads only canonical local facts. The current-session guard
// is shared with stop-sales; no provider/Panel call or private payload is read.
type OwnerOperations struct {
	reads    *OrderReads
	sales    *SalesStore
	ports    OwnerOperationPorts
	readOnly bool
}

func NewOwnerOperations(reads *OrderReads, sales *SalesStore) (*OwnerOperations, error) {
	if reads == nil || sales == nil || sales.authority == nil || reads.a.db != sales.db {
		return nil, orderdraft.ErrInvalid
	}
	return &OwnerOperations{reads: reads, sales: sales}, nil
}

// NewOwnerOperationsReadOnly binds canonical status reads while the commercial
// business policy is intentionally absent. It never binds mutation commands or
// order-detail reads that require business quote policy.
func NewOwnerOperationsReadOnly(sales *SalesStore) (*OwnerOperations, error) {
	if sales == nil || sales.authority == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &OwnerOperations{sales: sales, readOnly: true}, nil
}

type OperationOrder struct {
	ID             string    `json:"id"`
	OwnerID        string    `json:"user_id"`
	Kind           string    `json:"kind"`
	State          string    `json:"state"`
	AmountMinor    int64     `json:"amount_minor,string"`
	Currency       string    `json:"currency"`
	PaidMinor      int64     `json:"paid_minor,string"`
	RefundedMinor  int64     `json:"refunded_minor,string"`
	AttemptID      string    `json:"attempt_id,omitempty"`
	AttemptState   string    `json:"attempt_state,omitempty"`
	ProviderStatus string    `json:"provider_status,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}
type OperationRefund struct {
	ID          string     `json:"id"`
	OrderID     string     `json:"order_id"`
	OwnerID     string     `json:"user_id"`
	State       string     `json:"state"`
	AmountMinor int64      `json:"amount_minor,string"`
	AttemptID   string     `json:"attempt_id,omitempty"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
}
type OperationRefundEvent struct {
	ID          string `json:"id"`
	OrderID     string `json:"order_id"`
	OwnerID     string `json:"user_id"`
	AmountMinor int64  `json:"amount_minor,string"`
	Currency    string `json:"currency"`
}
type OperationRevoke struct {
	ID          string    `json:"command_id"`
	OwnerID     string    `json:"user_id"`
	RequestedAt time.Time `json:"requested_at"`
}
type OperationProjection struct {
	IdentityID        string                `json:"identity_id"`
	OwnerID           string                `json:"user_id"`
	Mode              string                `json:"mode"`
	Phase             string                `json:"phase"`
	Desired           int64                 `json:"desired_generation,string"`
	Applied           int64                 `json:"applied_generation,string"`
	AttemptID         string                `json:"attempt_id,omitempty"`
	AttemptStarted    time.Time             `json:"attempt_started_at,omitempty"`
	AttemptGeneration int64                 `json:"attempt_generation,string,omitempty"`
	LastSafeError     string                `json:"last_safe_error,omitempty"`
	NextCheckAt       *time.Time            `json:"next_check_at,omitempty"`
	LastCheckAt       *time.Time            `json:"last_check_at,omitempty"`
	CheckStatus       string                `json:"check_status,omitempty"`
	Before            *OperationNativeState `json:"before,omitempty"`
	Requested         OperationNativeState  `json:"requested"`
	Current           *OperationNativeState `json:"current,omitempty"`
}

// OperationNativeState is an allowlisted administrator read model. Squad IDs,
// provider payloads and raw desired projection data are intentionally omitted.
type OperationNativeState struct {
	Enabled           bool       `json:"enabled"`
	Devices           *int64     `json:"devices,omitempty"`
	Expiry            *time.Time `json:"expiry,omitempty"`
	TrafficLimitBytes *int64     `json:"traffic_limit_bytes,omitempty"`
	TrafficStrategy   string     `json:"traffic_strategy,omitempty"`
	SquadCount        int        `json:"squad_count"`
	Status            string     `json:"status,omitempty"`
}

func operationNativeState(target VPNNativeTarget) OperationNativeState {
	return OperationNativeState{Enabled: target.Enabled, Devices: target.Devices, Expiry: target.Expiry, TrafficLimitBytes: target.TrafficLimitBytes, TrafficStrategy: target.TrafficStrategy, SquadCount: len(target.Squads)}
}

type OperationInboundEvent struct {
	OccurredAt time.Time `json:"occurred_at"`
	PolicyHash string    `json:"policy_hash"`
	State      string    `json:"state"`
	Reason     string    `json:"reason"`
}
type OperationsView struct {
	Actions       []string                `json:"actions"`
	SchemaVersion int                     `json:"schema_version"`
	Limit         int                     `json:"limit"`
	Orders        []OperationOrder        `json:"orders"`
	Refunds       []OperationRefund       `json:"refunds"`
	RefundEvents  []OperationRefundEvent  `json:"refund_events"`
	Sales         []SalesPolicy           `json:"sales"`
	InFlight      []SalesAdmission        `json:"inflight"`
	Revokes       []OperationRevoke       `json:"revokes"`
	Projections   []OperationProjection   `json:"projections"`
	InboundEvents []OperationInboundEvent `json:"inbound_events"`
	OwnerID       string                  `json:"user_id,omitempty"`
	Conditions    *orderdto.Conditions    `json:"conditions,omitempty"`
}

// Each collection is independently bounded. The owner filter also scopes cases,
// refunds and native work. Native generations never mean physical acceptance.
func (s *OwnerOperations) Read(ctx context.Context, owner string, limit int) (OperationsView, error) {
	out := OperationsView{Actions: s.actions(), SchemaVersion: 1, Limit: limit, OwnerID: owner, Orders: []OperationOrder{}, Refunds: []OperationRefund{}, RefundEvents: []OperationRefundEvent{}, Sales: []SalesPolicy{}, InFlight: []SalesAdmission{}, Revokes: []OperationRevoke{}, Projections: []OperationProjection{}, InboundEvents: []OperationInboundEvent{}}
	if actor.FromContext(ctx).Authorize(actor.Owner, "") != nil {
		return out, actor.ErrForbidden
	}
	if limit < 1 || limit > 100 || (owner != "" && !validCatalogID(owner)) {
		return out, orderdraft.ErrInvalid
	}
	if owner != "" && s.reads == nil {
		return out, ErrOperationUnavailable
	}
	tx, err := s.sales.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = s.sales.authorize(ctx, tx, s.sales.now().UTC()); err != nil {
		return out, err
	}
	// All values are selected explicitly: never serialize snapshot/evidence,
	// merchant credentials, invoice URLs, raw hardware IDs or remote desired state.
	rows, err := tx.QueryContext(ctx, `SELECT o.id,o.user_id,o.kind,o.status,o.amount_minor,o.currency,o.created_at,
 COALESCE((SELECT sum(f.amount_minor) FROM financial_events f WHERE f.order_id=o.id AND f.kind='paid'),0),
 COALESCE((SELECT sum(f.amount_minor) FROM financial_events f WHERE f.order_id=o.id AND f.kind='refund'),0),
 COALESCE(p.id::text,''),COALESCE(p.state,''),COALESCE(p.provider_status,'')
 FROM orders o LEFT JOIN LATERAL (SELECT id,state,provider_status FROM payment_attempts WHERE order_id=o.id ORDER BY created_at DESC,id DESC LIMIT 1) p ON true
 WHERE ($1='' OR o.user_id::text=$1) ORDER BY o.created_at DESC,o.id DESC LIMIT $2`, owner, limit)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v OperationOrder
		if err = rows.Scan(&v.ID, &v.OwnerID, &v.Kind, &v.State, &v.AmountMinor, &v.Currency, &v.CreatedAt, &v.PaidMinor, &v.RefundedMinor, &v.AttemptID, &v.AttemptState, &v.ProviderStatus); err != nil {
			rows.Close()
			return out, err
		}
		out.Orders = append(out.Orders, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT r.id,r.order_id,r.user_id,r.state,r.amount_minor,
	COALESCE((SELECT f.attempt_id::text FROM financial_events f WHERE f.order_id=r.order_id AND f.user_id=r.user_id AND f.kind='paid' ORDER BY f.received_at DESC,f.id DESC LIMIT 1),''),
 a.occurred_at
 FROM refund_requests r LEFT JOIN admin_audit a ON a.id=r.id AND a.action='refund_requested'
 WHERE ($1='' OR r.user_id::text=$1) ORDER BY a.occurred_at DESC NULLS LAST,r.id LIMIT $2`, owner, limit)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v OperationRefund
		var created sql.NullTime
		if err = rows.Scan(&v.ID, &v.OrderID, &v.OwnerID, &v.State, &v.AmountMinor, &v.AttemptID, &created); err != nil {
			rows.Close()
			return out, err
		}
		if created.Valid {
			at := created.Time
			v.CreatedAt = &at
		}
		out.Refunds = append(out.Refunds, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,order_id,user_id,amount_minor,currency FROM financial_events WHERE kind='refund' AND ($1='' OR user_id::text=$1) ORDER BY received_at DESC,id DESC LIMIT $2`, owner, limit)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v OperationRefundEvent
		if err = rows.Scan(&v.ID, &v.OrderID, &v.OwnerID, &v.AmountMinor, &v.Currency); err != nil {
			rows.Close()
			return out, err
		}
		out.RefundEvents = append(out.RefundEvents, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT scope,mode,actor,reason,revision,changed_at FROM sales_policy WHERE scope='all'`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v SalesPolicy
		if err = rows.Scan(&v.Scope, &v.Mode, &v.Actor, &v.Reason, &v.Revision, &v.ChangedAt); err != nil {
			rows.Close()
			return out, err
		}
		out.Sales = append(out.Sales, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT p.identity_id,r.user_id,r.mode,p.phase,p.desired_generation,p.applied_generation,
 COALESCE(a.id::text,''),COALESCE(a.started_at,'epoch'::timestamptz),COALESCE(a.generation,0),COALESCE(a.terminal_proof,'null'::jsonb),COALESCE(p.last_safe_error,''),p.desired,p.applied_proof,p.next_attempt_at,
 c.occurred_at,c.safe_diff->>'result',c.safe_diff->'panel'
 FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id
 LEFT JOIN vpn_write_attempts a ON a.id=p.last_attempt_id
 LEFT JOIN LATERAL (SELECT occurred_at,safe_diff FROM admin_audit WHERE action='vpn_panel_reconciliation' AND safe_diff->>'identity_id'=p.identity_id::text AND safe_diff->>'attempt_id'=COALESCE(a.id::text,'') ORDER BY occurred_at DESC,id DESC LIMIT 1) c ON true
 WHERE ($1='' OR r.user_id::text=$1) AND (p.phase IN ('inflight','unknown') OR p.applied_generation<p.desired_generation)
 ORDER BY p.oldest_due_at,p.identity_id LIMIT $2`, owner, limit)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v OperationProjection
		var desiredRaw, appliedRaw, attemptProofRaw, panelRaw []byte
		var nextCheck, lastCheck sql.NullTime
		var checkStatus sql.NullString
		if err = rows.Scan(&v.IdentityID, &v.OwnerID, &v.Mode, &v.Phase, &v.Desired, &v.Applied, &v.AttemptID, &v.AttemptStarted, &v.AttemptGeneration, &attemptProofRaw, &v.LastSafeError, &desiredRaw, &appliedRaw, &nextCheck, &lastCheck, &checkStatus, &panelRaw); err != nil {
			rows.Close()
			return out, err
		}
		var desired VPNDesired
		if err = json.Unmarshal(desiredRaw, &desired); err != nil {
			rows.Close()
			return out, err
		}
		v.Requested = operationNativeState(desired.Native)
		if len(appliedRaw) > 0 {
			var proof VPNCompletion
			if json.Unmarshal(appliedRaw, &proof) == nil && proof.ReadbackKnown {
				before := operationNativeState(proof.Observed)
				before.Status = proof.ObservedStatus
				if before.Status == "" {
					if before.Enabled {
						before.Status = "ACTIVE"
					} else {
						before.Status = "DISABLED"
					}
				}
				v.Before = &before
			}
		}
		if nextCheck.Valid && v.Applied < v.Desired {
			at := nextCheck.Time.UTC()
			v.NextCheckAt = &at
		}
		if lastCheck.Valid {
			at := lastCheck.Time.UTC()
			v.LastCheckAt = &at
		}
		v.CheckStatus = checkStatus.String
		if len(panelRaw) > 0 && string(panelRaw) != "null" {
			var current OperationNativeState
			if json.Unmarshal(panelRaw, &current) == nil {
				v.Current = &current
			}
		}
		if v.Current == nil && v.Phase == "terminal" && v.Applied < v.Desired && len(attemptProofRaw) > 0 {
			var proof VPNCompletion
			if json.Unmarshal(attemptProofRaw, &proof) == nil && proof.Kind == StockObservationKind && proof.ReadbackKnown && !proof.StockObservedAt.IsZero() {
				current := operationNativeState(proof.Observed)
				current.Status = proof.ObservedStatus
				v.Current = &current
				if v.Before == nil {
					before := current
					v.Before = &before
				}
				at := proof.StockObservedAt.UTC()
				v.LastCheckAt = &at
				if v.CheckStatus == "" && v.AttemptGeneration < v.Desired {
					v.CheckStatus = "previous_state_confirmed"
				}
			}
		}
		out.Projections = append(out.Projections, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT occurred_at,safe_diff->>'policy_hash',safe_diff->>'state',safe_diff->>'reason' FROM admin_audit WHERE action='inbound_drift' ORDER BY occurred_at DESC,id DESC LIMIT $1`, limit)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v OperationInboundEvent
		if err = rows.Scan(&v.OccurredAt, &v.PolicyHash, &v.State, &v.Reason); err != nil {
			rows.Close()
			return out, err
		}
		out.InboundEvents = append(out.InboundEvents, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,safe_diff->>'owner_id',occurred_at FROM admin_audit WHERE action='credential_revoke_requested' AND ($1='' OR safe_diff->>'owner_id'=$1) ORDER BY occurred_at DESC,id DESC LIMIT $2`, owner, limit)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var v OperationRevoke
		if err = rows.Scan(&v.ID, &v.OwnerID, &v.RequestedAt); err != nil {
			rows.Close()
			return out, err
		}
		out.Revokes = append(out.Revokes, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	// Existing store rechecks current permission. No claim of an atomic global
	// snapshot across these two bounded queries; every write rechecks its fences.
	out.InFlight, err = s.sales.inFlight(ctx, owner, limit)
	if err != nil {
		return out, err
	}
	if owner != "" {
		tx, state, _, now, e := s.reads.a.begin(ctx, owner)
		if e != nil {
			return out, e
		}
		defer tx.Rollback()
		if _, e = s.sales.authorize(ctx, tx, now); e != nil {
			return out, e
		}
		terms, e := s.reads.a.refresh(ctx, tx, owner, state, now)
		if e != nil {
			return out, e
		}
		conditions, e := s.reads.conditions(ctx, tx, owner, terms, now)
		if e != nil {
			return out, e
		}
		if e = tx.Commit(); e != nil {
			return out, e
		}
		out.Conditions = &conditions
	}
	return out, nil
}
