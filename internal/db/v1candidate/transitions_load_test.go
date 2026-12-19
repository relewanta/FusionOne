package v1candidate

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/entitlement"
)

// This measures the actual PostgreSQL source half of catch-up, with the normal
// DB clock and batch bounds. Fixture grants/remote references do not certify
// native throughput or the complete T094 thirty-minute acceptance profile.
func TestTransitionSQLThousandDueWithRealDatabaseClock(t *testing.T) {
	f, _, _ := deviceLimitFixture(t)
	terms, err := f.a.ReadTerms(t.Context(), f.c.OwnerID)
	require.NoError(t, err)
	policy := terms.Current.Policy.Snapshot()
	var databaseNow time.Time
	require.NoError(t, f.a.db.QueryRow(`SELECT clock_timestamp()`).Scan(&databaseNow))
	*f.now = databaseNow.Add(-48 * time.Hour)
	boundary := f.now.Add(24 * time.Hour)
	const count = 1000
	for n := range count {
		owner := id(50000 + n)
		exec(t, f.a.db, `INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, owner)
		exec(t, f.a.db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,$3,'current'),($4,$2,'bypass',1,$5,'current')`, id(52000+n*2), owner, fmt.Sprintf("fixture:load:%d:ordinary", n), id(52001+n*2), fmt.Sprintf("fixture:load:%d:bypass", n))
		_, err = f.a.GrantNonpaid(t.Context(), owner, entitlement.Source{Kind: "operator", Ref: fmt.Sprintf("fixture-load-%d", n), Actor: "fixture", Reason: "isolated-source-load-only"}, policy, 1)
		require.NoError(t, err)
	}
	p, err := NewTransitionProcessor(f.a)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	started := time.Now()
	seen := make(map[string]bool, count)
	for batch := 0; batch < 6; batch++ {
		rows, more, err := p.CatchUp(ctx, 50, 4)
		require.NoError(t, err)
		for _, row := range rows {
			require.False(t, seen[row.OwnerID], "due owner must not be processed twice")
			seen[row.OwnerID] = true
			require.Equal(t, boundary, row.OriginalDueAt)
			require.False(t, row.ComputedAt.Before(databaseNow), "allocation fixture clock cannot replace the DB transition clock")
		}
		if !more {
			break
		}
	}
	require.Len(t, seen, count)
	elapsed := time.Since(started)
	rows, more, err := p.CatchUp(ctx, 50, 4)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.False(t, more)
	var sources, due, enabled int
	require.NoError(t, f.a.db.QueryRow(`SELECT (SELECT count(*) FROM access_periods WHERE source_ref LIKE 'fixture-load-%'),(SELECT count(*) FROM account_entitlement_projection WHERE next_transition_at<=clock_timestamp()),(SELECT count(*) FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE r.remote_ref LIKE 'fixture:load:%' AND p.desired->'native'->>'enabled'='true')`).Scan(&sources, &due, &enabled))
	require.Equal(t, count, sources, "catch-up/replay must not create or erase source grants")
	require.Zero(t, due)
	require.Zero(t, enabled)
	t.Logf("actual PG source catch-up: owners=%d elapsed_ms=%d owners_per_second=%.2f; native/API RPS UNRUN", count, elapsed.Milliseconds(), count/elapsed.Seconds())
}
