package v1candidate

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
)

type credentialFixtureAuthority struct{ session salesFixtureAuthority }

func (a *credentialFixtureAuthority) AuthorizeCredentialRevoke(ctx context.Context, tx *sql.Tx, p actor.Principal, _ string, now time.Time) error {
	return a.session.AuthorizeSales(ctx, tx, p, now)
}
func TestCredentialRevokeSQLConcurrentBothModesQuotaBarrierAndRights(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	owner := salesOwner(*f.now)
	_, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 0, "revoke_open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "revoke_used"), false)
	require.NoError(t, err)
	auth := &credentialFixtureAuthority{}
	store, err := NewCredentialRevoke(f.q, auth)
	require.NoError(t, err)
	var rev int64
	require.NoError(t, f.db.QueryRow(`SELECT revision FROM users WHERE id=$1`, f.owner).Scan(&rev))
	c := CredentialCommand{ID: id(2900), OwnerID: f.owner, Reason: "owner_revoke", ExpectedRevision: rev}
	require.ErrorIs(t, store.Request(ctx, c), actor.ErrForbidden)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- store.Request(owner, c) }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	var count int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='credential_revoke_requested'`).Scan(&count))
	require.Equal(t, 1, count)
	changed := c
	changed.Reason = "other_reason"
	require.ErrorIs(t, store.Request(owner, changed), ErrVPNStale)
	require.ErrorIs(t, store.Retire(owner, f.owner, c.ID), ErrQuotaBarrier)
	drainQuotaFixture(t, &f)
	var enabled int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM vpn_projection WHERE desired->'native'->>'enabled'='true'`).Scan(&enabled))
	require.Zero(t, enabled)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "revoke_settled"), true)
	require.NoError(t, err)
	require.NoError(t, store.Retire(owner, f.owner, c.ID))
	drainQuotaFixture(t, &f)
	require.NoError(t, store.Retire(owner, f.owner, c.ID))
	drainQuotaFixture(t, &f)
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM remote_identities WHERE state='retired'`).Scan(&count))
	require.Equal(t, 2, count)
	var remaining int64
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes-billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&remaining))
	require.EqualValues(t, 7_000_000_000, remaining)
	terms, err := f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	require.EqualValues(t, 4, terms.Devices)
	require.NotNil(t, terms.Expiry)
	auth.session.revoked = true
	require.ErrorIs(t, store.Request(owner, c), actor.ErrForbidden)
}
func TestCredentialRevokeSQLUnknownOldWriteRestartRestoreAndEpochFences(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := context.Background()
	owner := salesOwner(*f.now)
	f.driver.unknown = true
	_, err := f.q.RunOnce(ctx, f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	auth := &credentialFixtureAuthority{}
	store, err := NewCredentialRevoke(f.q, auth)
	require.NoError(t, err)
	var rev int64
	require.NoError(t, f.a.db.QueryRow(`SELECT revision FROM users WHERE id=$1`, f.c.OwnerID).Scan(&rev))
	c := CredentialCommand{ID: id(2910), OwnerID: f.c.OwnerID, Reason: "owner_revoke_unknown", ExpectedRevision: rev}
	require.NoError(t, store.Request(owner, c))
	require.ErrorIs(t, store.Retire(owner, c.OwnerID, c.ID), ErrVPNTerminal)
	a, err := NewPeriodAllocator(ctx, f.a.db, func() time.Time { return *f.now }, nil, nil)
	require.NoError(t, err)
	_, err = NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	q, err := NewVPNQueue(ctx, a, f.q.policy, f.driver)
	require.NoError(t, err)
	restarted, err := NewCredentialRevoke(q, auth)
	require.NoError(t, err)
	*f.now = f.now.Add(11 * time.Second)
	f.driver.getOnly = true
	_, err = q.RunOnce(ctx, f.ordinary)
	require.ErrorIs(t, err, ErrVPNTerminal)
	require.ErrorIs(t, restarted.Retire(owner, c.OwnerID, c.ID), ErrVPNTerminal)
	*f.now = f.now.Add(11 * time.Second)
	f.driver.getOnly = false
	f.driver.unknown = false
	applied, err := q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	require.False(t, applied, "late old active write is NOT revoke acknowledgement")
	// Persistent intent re-derived by the new allocator still blocks old identities.
	_, err = q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	_, err = q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	require.NoError(t, restarted.Retire(owner, c.OwnerID, c.ID))
	// Apply the changed retired-identity/admission projection before testing an
	// unrelated epoch fence; outstanding projection work correctly blocks retire.
	_, err = q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	_, err = q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	// Restored old command cannot become a fresh revocation/retirement proof.
	exec(t, f.a.db, `UPDATE security_recovery_state SET restore_epoch=$1`, id(2911))
	require.ErrorIs(t, restarted.Retire(owner, c.OwnerID, c.ID), ErrVPNUnavailable)
	exec(t, f.a.db, `UPDATE security_recovery_state SET restore_epoch=$1`, f.epoch)
	exec(t, f.a.db, `UPDATE remote_identities SET epoch=epoch+1 WHERE id=$1`, f.ordinary)
	require.ErrorIs(t, restarted.Retire(owner, c.OwnerID, c.ID), ErrVPNStale)
}
