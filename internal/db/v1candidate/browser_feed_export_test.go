package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

type BrowserFeedFixture struct {
	DB        *sql.DB
	Queue     *VPNQueue
	Tokens    *SubscriptionTokens
	Owner     string
	Now       func() time.Time
	Pause     func() error
	Retire    func() error
	Hold      func() error
	Reconcile func()
}

func NewBrowserFeedFixture(t *testing.T) BrowserFeedFixture {
	t.Helper()
	f := quotaNativeSetup(t)
	// Explicit local request authority only; no Panel/Node proof is inferred.
	f.s.a.devices.authority = subscriptionFeedFixtureAuthority{}
	hash := sha256.Sum256([]byte("p136-synthetic-device"))
	require.NoError(t, f.q.AdmitFeedHWID(t.Context(), f.owner, hex.EncodeToString(hash[:])))
	drainQuotaFixture(t, &f)
	// This pipeline exercises an actually enabled bypass feed. The ordinary
	// paid identity alone leaves its native projection disabled by design.
	_, err := f.s.OpenGeneration(t.Context(), quotaEvidence(f, 1, 0, 0, 0, 0, "browser-feed-open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	seedOpenSalesFixture(t, f.db)
	s, owner, _ := fixtureSales(t, f.db, f.now)
	tokens, err := NewSubscriptionTokens(f.q.periods)
	require.NoError(t, err)
	return BrowserFeedFixture{DB: f.db, Queue: f.q, Tokens: tokens, Owner: f.owner, Now: func() time.Time { return *f.now }, Reconcile: func() { drainQuotaFixture(t, &f) }, Pause: func() error {
		_, e := s.Change(owner, SalesChange{ID: uuid.NewString(), Scope: "all", Mode: "paused", Reason: "synthetic_feed_pause", ExpectedRevision: 1})
		return e
	}, Retire: func() error {
		_, e := f.db.ExecContext(context.Background(), `UPDATE remote_identities SET state='retired' WHERE id=$1`, f.bypass)
		return e
	}, Hold: func() error {
		_, e := f.db.ExecContext(context.Background(), `UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
		return e
	}}
}
