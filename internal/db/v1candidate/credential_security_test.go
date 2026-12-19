package v1candidate

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"path/filepath"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/recovery"
	"sync"
	"testing"
	"time"
)

type credentialSecurityVault struct {
	*recovery.LocalStore
	mu            sync.Mutex
	calls, failAt int
	before        func()
}

func (v *credentialSecurityVault) Facts(context.Context) (recovery.StoreFacts, error) {
	return recovery.StoreFacts{Private: true, WriteOnce: true, OffNode: true, DataPolicyRef: "VAULT-01", EvidenceRef: "synthetic-only"}, nil
}
func (v *credentialSecurityVault) PutIfAbsent(ctx context.Context, e recovery.Envelope) (recovery.Stored, error) {
	if v.before != nil {
		v.before()
	}
	v.mu.Lock()
	v.calls++
	fail := v.calls == v.failAt
	v.mu.Unlock()
	if fail {
		return recovery.Stored{}, errors.New("synthetic partial vault outage")
	}
	return v.LocalStore.PutIfAbsent(ctx, e)
}
func TestCredentialSecuritySQLBothModesBeforeCommitAndEmergencyWithoutFalseRetirement(t *testing.T) {
	for _, scenario := range []string{"success", "partial_vault", "missing_journal", "local_audit_failure"} {
		t.Run(scenario, func(t *testing.T) {
			f := newQueueFixture(t, true)
			skew := time.Second
			reader, err := NewRestoreSessionReader(f.a.db, &skew)
			require.NoError(t, err)
			driver, err := NewRestoreVPNDriver(reader, f.driver, func() time.Time { return *f.now })
			require.NoError(t, err)
			f.q.driver = driver
			local, err := recovery.NewLocalStore(filepath.Join(t.TempDir(), "vault"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = local.Close() })
			vault := &credentialSecurityVault{LocalStore: local}
			if scenario == "partial_vault" {
				vault.failAt = 2
			}
			key, err := rsa.GenerateKey(rand.Reader, 3072)
			require.NoError(t, err)
			sealer, err := recovery.NewSealer(&key.PublicKey, []byte("0123456789abcdef0123456789abcdef"))
			require.NoError(t, err)
			guard, err := recovery.NewGuard(sealer, vault, "VAULT-01")
			require.NoError(t, err)
			var records []recovery.SecurityIntent
			var mu sync.Mutex
			journal, err := recovery.NewSecurityJournal(guard, func(ctx context.Context, i recovery.SecurityIntent) error {
				if actor.FromContext(ctx).Authorize(actor.Owner, "") != nil || i.Kind != "vpn_retire" {
					return actor.ErrForbidden
				}
				mu.Lock()
				records = append(records, i)
				mu.Unlock()
				return nil
			}, func() time.Time { return *f.now })
			require.NoError(t, err)
			if scenario == "missing_journal" {
				journal = nil
			}
			store, err := NewCredentialRevoke(f.q, &credentialFixtureAuthority{})
			require.NoError(t, err)
			store, err = store.WithR1Restrictions(journal, reader)
			require.NoError(t, err)
			store, err = store.WithProvisioner(&provisionFixture{})
			require.NoError(t, err) // binding must survive this existing builder
			var revision int64
			require.NoError(t, f.a.db.QueryRow(`SELECT revision FROM users WHERE id=$1`, f.c.OwnerID).Scan(&revision))
			command := CredentialCommand{ID: uuid.NewString(), OwnerID: f.c.OwnerID, Reason: "owner_revoke", ExpectedRevision: revision}
			owner := salesOwner(*f.now)
			vault.before = func() {
				var n int
				require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE id=$1`, command.ID).Scan(&n))
				require.Zero(t, n, "all external identities precede local request commit")
			}
			require.ErrorIs(t, store.Request(t.Context(), command), actor.ErrForbidden)
			stale := command
			stale.ExpectedRevision++
			require.ErrorIs(t, store.Request(owner, stale), ErrVPNStale)
			require.Empty(t, records)
			var beforeFinance, beforePeriods string
			require.NoError(t, f.a.db.QueryRow(`SELECT jsonb_agg(to_jsonb(f))::text FROM financial_events f`).Scan(&beforeFinance))
			require.NoError(t, f.a.db.QueryRow(`SELECT jsonb_agg(to_jsonb(p))::text FROM access_periods p`).Scan(&beforePeriods))
			if scenario == "local_audit_failure" {
				exec(t, f.a.db, `ALTER TABLE admin_audit ADD CONSTRAINT synthetic_credential_failure CHECK(action<>'credential_revoke_requested') NOT VALID`)
			}
			err = store.Request(owner, command)
			var requests int
			require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE id=$1 AND action='credential_revoke_requested'`, command.ID).Scan(&requests))
			if scenario == "success" {
				require.NoError(t, err)
				require.Equal(t, 1, requests)
				require.Len(t, records, 2)
				seen := map[string]int64{}
				for _, r := range records {
					seen[r.SubjectID] = r.RetiredEpoch
				}
				require.Equal(t, map[string]int64{f.ordinary: 1, f.bypass: 1}, seen)
				require.NoError(t, store.Request(owner, command))
				require.Len(t, records, 2, "idempotent prior request does not repeat external writes")
			} else {
				require.Error(t, err)
				require.Zero(t, requests)
				if scenario == "local_audit_failure" {
					require.ErrorIs(t, err, recovery.ErrSecurityResolution)
				} else {
					require.ErrorIs(t, err, recovery.ErrSecurityPending)
				}
				p, e := reader.ReadSessionPolicy(t.Context())
				require.NoError(t, e)
				require.True(t, p.Hold)
				require.Equal(t, f.epoch, p.Epoch)
				var state string
				require.NoError(t, f.a.db.QueryRow(`SELECT access_state FROM users WHERE id=$1`, f.c.OwnerID).Scan(&state))
				require.Equal(t, "recovery_hold", state)
				var enabled int
				require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM vpn_projection WHERE desired->'native'->>'enabled'='true'`).Scan(&enabled))
				require.Zero(t, enabled)
			}
			var retired int
			require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM remote_identities WHERE state='retired'`).Scan(&retired))
			require.Zero(t, retired, "request/pending is not terminal retirement")
			require.Zero(t, f.driver.writes)
			require.Zero(t, f.driver.resolves)
			var after string
			require.NoError(t, f.a.db.QueryRow(`SELECT jsonb_agg(to_jsonb(f))::text FROM financial_events f`).Scan(&after))
			require.JSONEq(t, beforeFinance, after)
			require.NoError(t, f.a.db.QueryRow(`SELECT jsonb_agg(to_jsonb(p))::text FROM access_periods p`).Scan(&after))
			require.JSONEq(t, beforePeriods, after)
		})
	}
}
