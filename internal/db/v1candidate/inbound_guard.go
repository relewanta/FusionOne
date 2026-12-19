package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/catalog"
)

var ErrInboundUnsafe = errors.New("inbound_separation_unverified")

// Structurally satisfied by the existing RemnawaveBypassPanel adapter; this
// port can only read squad membership, never write a user/Node configuration.
type InboundReader interface {
	SquadInbounds(context.Context, uuid.UUID) ([]uuid.UUID, error)
}
type inboundReadClassifier interface{ InboundReadClass() string }

func inboundFailureClass(err error) string {
	var classified inboundReadClassifier
	if errors.As(err, &classified) {
		switch classified.InboundReadClass() {
		case "panel_request_failed", "panel_response_unexpected":
			return classified.InboundReadClass()
		}
	}
	return "panel_request_failed"
}

type InboundGuard struct {
	a      *PeriodAllocator
	reader InboundReader
	bypass []uuid.UUID
	fresh  time.Duration
}

func (g *InboundGuard) OwnsQueue(q *VPNQueue) bool {
	return g != nil && q != nil && g.a == q.periods
}

func NewInboundGuard(a *PeriodAllocator, r InboundReader, bypass []uuid.UUID, fresh time.Duration) (*InboundGuard, error) {
	if a == nil || r == nil || (reflect.ValueOf(r).Kind() == reflect.Pointer && reflect.ValueOf(r).IsNil()) || len(bypass) == 0 || len(bypass) > 100 || fresh <= 0 || fresh > 5*time.Minute || fresh%time.Microsecond != 0 {
		return nil, ErrInboundUnsafe
	}
	ids := append([]uuid.UUID(nil), bypass...)
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	for i, id := range ids {
		if id == uuid.Nil || (i > 0 && id == ids[i-1]) {
			return nil, ErrInboundUnsafe
		}
	}
	return &InboundGuard{a, r, ids, fresh}, nil
}

// No row, stale observation or unknown membership always closes new sales and
// native access. This never deletes purchased rights or manufactures a refund.
func policySafety(ctx context.Context, tx *sql.Tx, hash string, now time.Time) (bool, time.Time, error) {
	var clear bool
	var until time.Time
	err := tx.QueryRowContext(ctx, `SELECT c.state='clear' AND c.bypass_hash=s.bypass_hash AND c.checked_at<=$2 AND c.valid_until>$2,c.valid_until FROM inbound_policy_checks c CROSS JOIN inbound_guard_state s WHERE s.singleton AND c.policy_hash=$1`, hash, now).Scan(&clear, &until)
	if errors.Is(err, sql.ErrNoRows) {
		return false, time.Time{}, nil
	}
	return clear, until, err
}
func requireSafePolicy(ctx context.Context, tx *sql.Tx, hash string, now time.Time) error {
	ok, _, err := policySafety(ctx, tx, hash, now)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInboundUnsafe
	}
	return nil
}
func inboundSaleLock(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('fusion:inbound-policy',0))`)
	return err
}

func (g *InboundGuard) policies(ctx context.Context) (map[string]catalog.Policy, error) {
	policies := map[string]catalog.Policy{}
	var id string
	var revision int64
	var devices int
	var raw []byte
	err := g.a.db.QueryRowContext(ctx, `SELECT id,revision,included_devices,ordinary_policy FROM product_policy WHERE singleton`).Scan(&id, &revision, &devices, &raw)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if err == nil {
		var groups struct {
			Squads []string `json:"squad_uuids"`
		}
		if strictCatalogJSON(raw, &groups) != nil {
			return nil, ErrInboundUnsafe
		}
		p, err := catalog.NewPolicy(catalog.ServerPolicy{ID: id, Revision: revision, IncludedDevices: devices, SquadUUIDs: groups.Squads})
		if err != nil {
			return nil, err
		}
		policies[p.Hash()] = p
	}
	// Reuse sourced-period decoding: paid policy_snapshot is a WHOLE quote,
	// while nonpaid snapshots contain ServerPolicy directly. Their source hash
	// must not be confused with the shared routing-policy hash.
	rows, err := g.a.db.QueryContext(ctx, periodSelect+` WHERE p.state IN ('pending_activation','active','future') AND p.ends_at>$1`, g.a.now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanPeriod(rows)
		if err != nil {
			return nil, err
		}
		policies[p.Policy.Hash()] = p.Policy
	}
	return policies, rows.Err()
}

type InboundCheck struct{ PolicyHash, State, Reason string }

// Audit is one bounded read-only membership pass outside SQL locks, then an
// atomic local quarantine+desired enqueue. Physical containment requires the
// same real terminal-capable writer as T035/T092, not a successful GET.
func (g *InboundGuard) Audit(ctx context.Context) ([]InboundCheck, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	observed := g.a.now().Round(0).UTC()
	var baseline int64
	err := g.a.db.QueryRowContext(ctx, `SELECT revision FROM inbound_guard_state WHERE singleton`).Scan(&baseline)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	policies, err := g.policies(ctx)
	if err != nil {
		return nil, err
	}
	all := map[uuid.UUID]bool{}
	for _, id := range g.bypass {
		all[id] = true
	}
	for _, p := range policies {
		for _, s := range p.Snapshot().SquadUUIDs {
			all[uuid.MustParse(s)] = true
		}
	}
	ids := make([]uuid.UUID, 0, len(all))
	for id := range all {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	membership := map[uuid.UUID][]uuid.UUID{}
	unknown := map[uuid.UUID]bool{}
	unknownReason := map[uuid.UUID]string{}
	for _, id := range ids {
		inbounds, e := g.reader.SquadInbounds(ctx, id)
		if e != nil {
			unknown[id] = true
			unknownReason[id] = inboundFailureClass(e)
			continue
		}
		if len(inbounds) == 0 || len(inbounds) > 10000 {
			unknown[id] = true
			unknownReason[id] = "membership_empty_or_oversized"
			continue
		}
		seen := map[uuid.UUID]bool{}
		for _, v := range inbounds {
			if v == uuid.Nil || seen[v] {
				unknown[id] = true
				unknownReason[id] = "membership_invalid"
			}
			seen[v] = true
		}
		inbounds = append([]uuid.UUID(nil), inbounds...)
		sort.Slice(inbounds, func(i, j int) bool { return inbounds[i].String() < inbounds[j].String() })
		membership[id] = inbounds
	}
	paid := map[uuid.UUID]bool{}
	paidUnknown := false
	paidUnknownReason := "bypass_membership_unknown"
	for _, id := range g.bypass {
		if unknown[id] && !paidUnknown {
			paidUnknown, paidUnknownReason = true, "bypass_"+unknownReason[id]
		}
		for _, v := range membership[id] {
			paid[v] = true
		}
	}
	hashes := make([]string, 0, len(policies))
	for hash := range policies {
		hashes = append(hashes, hash)
	}
	sort.Strings(hashes)
	result := make([]InboundCheck, 0, len(hashes))
	for _, hash := range hashes {
		c := InboundCheck{hash, "clear", "separate"}
		if paidUnknown {
			c.State, c.Reason = "unknown", paidUnknownReason
		}
		for _, raw := range policies[hash].Snapshot().SquadUUIDs {
			id := uuid.MustParse(raw)
			if unknown[id] {
				c.State, c.Reason = "unknown", "direct_"+unknownReason[id]
				continue
			}
			for _, v := range membership[id] {
				if paid[v] {
					c.State, c.Reason = "quarantined", "shared_inbound"
				}
			}
		}
		result = append(result, c)
	}
	bypassHash := decreaseHash(g.bypass)
	observationHash := decreaseHash(membership)
	persist, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	ctx = persist
	tx, err := g.a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:inbound-policy',0))`); err != nil {
		return nil, err
	}
	var current int64
	var currentBypass string
	err = tx.QueryRowContext(ctx, `SELECT revision,bypass_hash FROM inbound_guard_state WHERE singleton`).Scan(&current, &currentBypass)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if current != baseline || (currentBypass != "" && currentBypass != bypassHash) {
		return nil, ErrInboundUnsafe
	}
	// Lock owners in canonical order BEFORE changing safety rows. Ordinary rights
	// writers hold an owner lock but never wait for this global policy lock.
	rows, err := tx.QueryContext(ctx, `SELECT id,access_state FROM users ORDER BY id FOR UPDATE`)
	if err != nil {
		return nil, err
	}
	type owner struct{ id, state string }
	var owners []owner
	for rows.Next() {
		var o owner
		if err = rows.Scan(&o.id, &o.state); err != nil {
			rows.Close()
			return nil, err
		}
		owners = append(owners, o)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO inbound_guard_state(singleton,bypass_hash,observed_at,revision) VALUES(TRUE,$1,$2,1) ON CONFLICT(singleton) DO UPDATE SET bypass_hash=EXCLUDED.bypass_hash,observed_at=EXCLUDED.observed_at,revision=inbound_guard_state.revision+1`, bypassHash, observed)
	if err != nil {
		return nil, err
	}
	for _, c := range result {
		var oldState, oldHash, oldReason string
		err = tx.QueryRowContext(ctx, `SELECT state,observation_hash,reason FROM inbound_policy_checks WHERE policy_hash=$1`, c.PolicyHash).Scan(&oldState, &oldHash, &oldReason)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO inbound_policy_checks VALUES($1,$2,$3,$4,$5,$6,$7,1) ON CONFLICT(policy_hash) DO UPDATE SET bypass_hash=EXCLUDED.bypass_hash,state=EXCLUDED.state,reason=EXCLUDED.reason,observation_hash=EXCLUDED.observation_hash,checked_at=EXCLUDED.checked_at,valid_until=EXCLUDED.valid_until,revision=inbound_policy_checks.revision+1`, c.PolicyHash, bypassHash, c.State, c.Reason, observationHash, observed, observed.Add(g.fresh))
		if err != nil {
			return nil, err
		}
		if oldState != c.State || oldReason != c.Reason || oldHash != observationHash {
			raw, _ := json.Marshal(map[string]string{"policy_hash": c.PolicyHash, "state": c.State, "reason": c.Reason, "observation_hash": observationHash})
			_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'inbound_guard','observed_membership','inbound_drift',$2,$3)`, uuid.NewString(), string(raw), observed)
			if err != nil {
				return nil, err
			}
		}
	}
	for _, o := range owners {
		if _, err = g.a.refresh(ctx, tx, o.id, o.state, g.a.now().Round(0).UTC()); err != nil {
			return nil, err
		}
	}
	return result, tx.Commit()
}
