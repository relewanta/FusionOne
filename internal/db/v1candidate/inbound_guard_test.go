package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Synthetic membership/long-lived fixture only; never a real Native proof.
func seedSafeInboundFixture(t *testing.T, db *sql.DB, hash string, now time.Time) {
	t.Helper()
	bypassHash := decreaseHash([]uuid.UUID{uuid.MustParse(id(90))})
	exec(t, db, `INSERT INTO inbound_guard_state VALUES(TRUE,$1,$2,1) ON CONFLICT(singleton) DO NOTHING`, bypassHash, now)
	exec(t, db, `INSERT INTO inbound_policy_checks VALUES($1,$2,'clear','synthetic_fixture','synthetic_no_native_proof',$3,$4,1) ON CONFLICT(policy_hash) DO NOTHING`, hash, bypassHash, now, now.Add(100*365*24*time.Hour))
}

type inboundFixtureReader struct {
	mu      sync.Mutex
	members map[uuid.UUID][]uuid.UUID
	fail    bool
	hook    func()
}

func (r *inboundFixtureReader) SquadInbounds(_ context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.hook != nil {
		r.hook()
		r.hook = nil
	}
	if r.fail {
		return nil, errors.New("synthetic unavailable")
	}
	return append([]uuid.UUID(nil), r.members[id]...), nil
}
func inboundReaderFixture() *inboundFixtureReader {
	return &inboundFixtureReader{members: map[uuid.UUID][]uuid.UUID{uuid.MustParse("40000000-0000-4000-8000-000000000001"): {uuid.MustParse(id(91))}, uuid.MustParse(id(90)): {uuid.MustParse(id(92))}}}
}

func TestInboundGuardSQLFrozenDriftContainmentQueueAndRepair(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := context.Background()
	_, err := f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	_, err = f.q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	before, err := f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	r := inboundReaderFixture()
	g, err := NewInboundGuard(f.a, r, []uuid.UUID{uuid.MustParse(id(90))}, time.Minute)
	require.NoError(t, err)
	checks, err := g.Audit(ctx)
	require.NoError(t, err)
	require.Len(t, checks, 1)
	require.Equal(t, "clear", checks[0].State)
	// Remove bought policy from today's catalog: old frozen rights still audited.
	newSquad := uuid.MustParse(id(93))
	r.members[newSquad] = []uuid.UUID{uuid.MustParse(id(94))}
	exec(t, f.a.db, `UPDATE product_policy SET revision=revision+1,ordinary_policy=$1`, `{"squad_uuids":["10000000-0000-0000-0000-000000000093"]}`)
	oldSquad := uuid.MustParse("40000000-0000-4000-8000-000000000001")
	r.members[oldSquad] = append(r.members[oldSquad], uuid.MustParse(id(92)))
	checks, err = g.Audit(ctx)
	require.NoError(t, err)
	require.Len(t, checks, 2)
	var bad int
	for _, c := range checks {
		if c.State == "quarantined" {
			bad++
		}
	}
	require.Equal(t, 1, bad)
	terms, err := f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, before.Current.Period.End, terms.Current.Period.End)
	require.Equal(t, before.Current.Period.Devices, terms.Current.Period.Devices)
	var enabled bool
	require.NoError(t, f.a.db.QueryRow(`SELECT (desired->'native'->>'enabled')::boolean FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&enabled))
	require.False(t, enabled)
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	ready, err := f.q.CurrentReady(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.False(t, ready)
	// Current catalog is safe, but a new addon on the affected frozen policy is blocked.
	var safe bool
	tx, err := f.a.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	safe, _, err = policySafety(ctx, tx, before.Current.Policy.Hash(), *f.now)
	require.NoError(t, err)
	require.False(t, safe)
	tx.Rollback()
	r.members[oldSquad] = []uuid.UUID{uuid.MustParse(id(91))}
	_, err = g.Audit(ctx)
	require.NoError(t, err)
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	_, err = f.q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	ready, err = f.q.CurrentReady(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.True(t, ready, "repair requires new terminal targets, rights were never erased")
	var audits int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='inbound_drift'`).Scan(&audits))
	require.GreaterOrEqual(t, audits, 3)
}

func TestInboundGuardSQLFreshnessSalesAndUnknown(t *testing.T) {
	db, catalogReader, d, c, now := draftFixture(t)
	ctx := context.Background()
	a, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	r := inboundReaderFixture()
	g, err := NewInboundGuard(a, r, []uuid.UUID{uuid.MustParse(id(90))}, time.Minute)
	require.NoError(t, err)
	exec(t, db, `DELETE FROM inbound_policy_checks`)
	_, err = d.CreateOrdinary(ctx, c)
	require.ErrorIs(t, err, ErrInboundUnsafe)
	_, err = g.Audit(ctx)
	require.NoError(t, err)
	draft, err := d.CreateOrdinary(ctx, c)
	require.NoError(t, err)
	seedOpenSalesFixture(t, db)
	j, err := NewAttemptJournal(d)
	require.NoError(t, err)
	r.fail = true
	unknownChecks, auditErr := g.Audit(ctx)
	require.NoError(t, auditErr)
	require.NotEmpty(t, unknownChecks)
	require.Equal(t, "direct_panel_request_failed", unknownChecks[0].Reason)
	var persistedReason string
	require.NoError(t, db.QueryRow(`SELECT reason FROM inbound_policy_checks ORDER BY checked_at DESC LIMIT 1`).Scan(&persistedReason))
	require.Equal(t, "direct_panel_request_failed", persistedReason)
	_, err = j.Claim(ctx, AttemptCommand{ID: id(95), OrderID: draft.ID, OwnerID: c.OwnerID, Provider: "fixture", Merchant: "fixture", SnapshotHash: draft.Quote.Hash()})
	require.ErrorIs(t, err, ErrInboundUnsafe)
	r.fail = false
	_, err = g.Audit(ctx)
	require.NoError(t, err)
	*now = now.Add(time.Minute)
	terms, err := catalogReader.Select(ctx, c.OfferID)
	require.NoError(t, err)
	c.ID = id(96)
	c.SelectedTermsHash = terms.Hash()
	_, err = d.CreateOrdinary(ctx, c)
	require.ErrorIs(t, err, ErrInboundUnsafe, "exact freshness end is closed")
	_, err = g.Audit(ctx)
	require.NoError(t, err)
	_, err = d.CreateOrdinary(ctx, c)
	require.NoError(t, err)
	_, err = NewInboundGuard(a, r, []uuid.UUID{uuid.MustParse(id(90))}, 0)
	require.ErrorIs(t, err, ErrInboundUnsafe)
}

func TestInboundGuardSQLRefreshDoesNotRewriteNativeAndExpiryIsDue(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := context.Background()
	r := inboundReaderFixture()
	g, err := NewInboundGuard(f.a, r, []uuid.UUID{uuid.MustParse(id(90))}, time.Minute)
	require.NoError(t, err)
	_, err = g.Audit(ctx)
	require.NoError(t, err)
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	_, err = f.q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	var gen int64
	require.NoError(t, f.a.db.QueryRow(`SELECT desired_generation FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&gen))
	*f.now = f.now.Add(time.Second)
	_, err = g.Audit(ctx)
	require.NoError(t, err)
	var after int64
	require.NoError(t, f.a.db.QueryRow(`SELECT desired_generation FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&after))
	require.Equal(t, gen, after, "membership freshness alone must not trigger another native write")
	*f.now = f.now.Add(time.Minute)
	ids, err := f.q.Due(ctx, 100)
	require.NoError(t, err)
	require.Contains(t, ids, f.ordinary)
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	var enabled bool
	require.NoError(t, f.a.db.QueryRow(`SELECT (desired->'native'->>'enabled')::boolean FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&enabled))
	require.False(t, enabled)
	// Stale in-progress observation cannot replace a newer quarantine.
	r.hook = func() { exec(t, f.a.db, `UPDATE inbound_guard_state SET revision=revision+1`) }
	_, err = g.Audit(ctx)
	require.ErrorIs(t, err, ErrInboundUnsafe)
}
