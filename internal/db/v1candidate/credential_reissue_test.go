package v1candidate

import (
	"context"
	"fmt"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
)

type provisionFixture struct {
	mu       sync.Mutex
	seen     map[string]CredentialProvisioned
	failMode string
	before   func(CredentialProvisionScope)
}

func (*provisionFixture) Ready(context.Context) error { return nil }
func (p *provisionFixture) EnsureDisabled(ctx context.Context, s CredentialProvisionScope) (CredentialProvisioned, error) {
	if p.before != nil {
		p.before(s)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen == nil {
		p.seen = map[string]CredentialProvisioned{}
	}
	v, ok := p.seen[s.IdentityID]
	if !ok {
		v = CredentialProvisioned{RemoteRef: "fixture-new/" + s.IdentityID, Reference: "fixture_disabled_ownership"}
		p.seen[s.IdentityID] = v
	}
	if s.Mode == p.failMode {
		return CredentialProvisioned{}, ErrVPNUnknown
	}
	return v, nil
}
func (*provisionFixture) VerifyDisabled(CredentialProvisionScope, CredentialProvisioned) error {
	return nil
}
func reissueFixture(t *testing.T) (queueFixture, *CredentialRevoke, CredentialCommand) {
	f := newQueueFixture(t, true)
	owner := salesOwner(*f.now)
	s, err := NewCredentialRevoke(f.q, &credentialFixtureAuthority{})
	require.NoError(t, err)
	var rev int64
	require.NoError(t, f.a.db.QueryRow(`SELECT revision FROM users WHERE id=$1`, f.c.OwnerID).Scan(&rev))
	c := CredentialCommand{ID: id(33000), OwnerID: f.c.OwnerID, Reason: "fixture_replace", ExpectedRevision: rev}
	require.NoError(t, s.Request(owner, c))
	for _, identity := range []string{f.ordinary, f.bypass} {
		_, err = f.q.RunOnce(context.Background(), identity)
		require.NoError(t, err)
	}
	require.NoError(t, s.Retire(owner, c.OwnerID, c.ID))
	for _, identity := range []string{f.ordinary, f.bypass} {
		_, err = f.q.RunOnce(context.Background(), identity)
		require.NoError(t, err)
	}
	return f, s, c
}
func TestCredentialReissueSQLLostReplyRestartConcurrentAndNoLockDuringIO(t *testing.T) {
	f, s, c := reissueFixture(t)
	provider := &provisionFixture{failMode: "bypass"}
	provider.before = func(scope CredentialProvisionScope) {
		// Native provisioning must not hold the account lock/connection. The driver
		// probe acquires it on another transaction with a short local lock timeout.
		tx, err := f.a.db.BeginTx(context.Background(), nil)
		require.NoError(t, err)
		defer tx.Rollback()
		_, err = tx.Exec(`SET LOCAL lock_timeout='500ms'`)
		require.NoError(t, err)
		var rev int64
		require.NoError(t, tx.QueryRow(`SELECT revision FROM users WHERE id=$1 FOR UPDATE`, scope.OwnerID).Scan(&rev))
	}
	s, err := s.WithProvisioner(provider)
	require.NoError(t, err)
	owner := salesOwner(*f.now)
	require.ErrorIs(t, s.Reissue(owner, c.OwnerID, c.ID), ErrVPNUnknown)
	status, err := s.Case(owner, c.OwnerID, c.ID)
	require.NoError(t, err)
	require.Equal(t, "provisioning", status.State)
	var current int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM remote_identities WHERE state='current'`).Scan(&current))
	require.Zero(t, current, "half provision is not publishable")
	provider.failMode = ""
	provider.before = nil
	restarted, err := NewCredentialRevoke(f.q, &credentialFixtureAuthority{})
	require.NoError(t, err)
	restarted, err = restarted.WithProvisioner(provider)
	require.NoError(t, err)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- restarted.Reissue(owner, c.OwnerID, c.ID) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.Len(t, provider.seen, 2, "stable scoped ownership resolves lost creation reply without a second identity")
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM remote_identities WHERE state='current' AND epoch=2`).Scan(&current))
	require.Equal(t, 2, current)
	var retired, staged, money int
	require.NoError(t, f.a.db.QueryRow(`SELECT (SELECT count(*) FROM remote_identities WHERE state='retired'),(SELECT count(*) FROM admin_audit WHERE action='credential_reissue_staged'),(SELECT count(*) FROM financial_events)`).Scan(&retired, &staged, &money))
	require.Equal(t, 2, retired)
	require.Equal(t, 1, staged)
	require.Equal(t, 1, money)
	ready, err := f.q.CurrentReady(context.Background(), c.OwnerID)
	require.NoError(t, err)
	require.False(t, ready, "staged disabled identities are pending apply, not access completion")
	status, err = restarted.Case(owner, c.OwnerID, c.ID)
	require.NoError(t, err)
	require.Equal(t, "pending_apply", status.State)
	require.True(t, status.NativePending)
}
func TestCredentialReissueSQLRestoreAndPermissionChangeAfterProvisionClosePublish(t *testing.T) {
	for _, change := range []string{"restore", "permission"} {
		t.Run(change, func(t *testing.T) {
			f, s, c := reissueFixture(t)
			auth := &credentialFixtureAuthority{}
			s.authority = auth
			provider := &provisionFixture{}
			provider.before = func(scope CredentialProvisionScope) {
				if scope.Mode == "bypass" {
					if change == "restore" {
						exec(t, f.a.db, `UPDATE security_recovery_state SET restore_epoch=$1,revision=revision+1`, id(33099))
					} else {
						auth.session.revoked = true
					}
				}
			}
			s, err := s.WithProvisioner(provider)
			require.NoError(t, err)
			err = s.Reissue(salesOwner(*f.now), c.OwnerID, c.ID)
			require.Error(t, err, fmt.Sprint(change))
			var count int
			require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM remote_identities WHERE state='current'`).Scan(&count))
			require.Zero(t, count)
			require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='credential_reissue_staged'`).Scan(&count))
			require.Zero(t, count)
		})
	}
}
