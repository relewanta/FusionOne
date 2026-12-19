package recovery

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func securityFixture() SecurityIntent {
	return SecurityIntent{Version: 1, OperationID: uuid.NewString(), SubjectKind: "user", SubjectID: uuid.NewString(), Revision: 1, Kind: "ban", Actor: "fixture-owner", Reason: "fixture restriction", CreatedAt: time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)}
}
func securityJournalFixture(t *testing.T) (*SecurityJournal, *fakeRemoteAssertions, *rsa.PrivateKey) {
	t.Helper()
	key, sealer := keyFixture(t)
	store := flowStore(t)
	guard, err := NewGuard(sealer, store, "fixture-only-no-production-approval")
	require.NoError(t, err)
	journal, err := NewSecurityJournal(guard, func(context.Context, SecurityIntent) error { return nil }, func() time.Time { return securityFixture().CreatedAt })
	require.NoError(t, err)
	return journal, store, key
}
func TestSecurityIntentConfirmedBeforeMutationAndIdempotentCipher(t *testing.T) {
	j, store, key := securityJournalFixture(t)
	s := securityFixture()
	emergency := func(context.Context, SecurityIntent, string) error { t.Error("unexpected emergency"); return nil }
	apply := func(ctx context.Context, got SecurityIntent) error {
		// The actual encrypted local adapter must already contain a complete intent.
		e, err := store.read(ctx, s.binding())
		require.NoError(t, err)
		raw, err := OpenUnverified(key, e)
		require.NoError(t, err)
		var decoded SecurityIntent
		require.NoError(t, strictRecoveryJSON(raw, &decoded))
		require.Equal(t, s, decoded)
		require.Equal(t, s, got)
		return nil
	}
	require.NoError(t, j.Protect(t.Context(), s, apply, emergency))
	first, err := store.Head(t.Context(), s.binding())
	require.NoError(t, err)
	require.NoError(t, j.Protect(t.Context(), s, apply, emergency))
	second, err := store.Head(t.Context(), s.binding())
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.NotContains(t, fmt.Sprintf("%v %#v", s, s), s.SubjectID)
	// Confirmation after ACK loss is allowed only for the exact immutable record.
	store.failStage = "security_intent"
	store.writtenThenError = true
	s.OperationID = uuid.NewString()
	require.NoError(t, j.Protect(t.Context(), s, apply, emergency))
}
func TestSecurityIntentOutageConflictUnknownCommitAndAuthorization(t *testing.T) {
	j, store, _ := securityJournalFixture(t)
	s := securityFixture()
	applied, held := 0, 0
	apply := func(context.Context, SecurityIntent) error { applied++; return nil }
	emergency := func(ctx context.Context, _ SecurityIntent, reason string) error {
		require.NoError(t, ctx.Err())
		require.Contains(t, []string{"pending_external_protection", "uncertain_local_commit"}, reason)
		held++
		return nil
	}
	store.failStage = "security_intent"
	require.ErrorIs(t, j.Protect(t.Context(), s, apply, emergency), ErrSecurityPending)
	require.Zero(t, applied)
	require.Equal(t, 1, held)
	store.failStage = ""
	require.NoError(t, j.Protect(t.Context(), s, apply, emergency))
	changed := s
	changed.Revision++
	require.ErrorIs(t, j.Protect(t.Context(), changed, apply, emergency), ErrSecurityPending)
	require.Equal(t, 1, applied)
	unknown := func(context.Context, SecurityIntent) error { return errors.New("fixture uncertain commit") }
	require.ErrorIs(t, j.Protect(t.Context(), s, unknown, emergency), ErrSecurityResolution)
	meta, err := store.Head(t.Context(), s.binding())
	require.NoError(t, err)
	require.NotEmpty(t, meta.CipherHash)
	// Auth failure has no journal/deny side effects; no permissive auth default.
	j.authorize = func(context.Context, SecurityIntent) error { return errors.New("denied") }
	before := held
	s.OperationID = uuid.NewString()
	require.Error(t, j.Protect(t.Context(), s, apply, emergency))
	require.Equal(t, before, held)
	_, err = store.Head(t.Context(), s.binding())
	require.Error(t, err)
	// Local storage's real facts cannot pass as external protection.
	j.authorize = func(context.Context, SecurityIntent) error { return nil }
	j.guard.store = store.LocalStore
	require.ErrorIs(t, j.Protect(t.Context(), s, apply, emergency), ErrSecurityPending)
}
func TestSecurityIntentSchemaAndConcurrentWriteOnce(t *testing.T) {
	j, store, _ := securityJournalFixture(t)
	s := securityFixture()
	for _, kind := range []string{"unban", "role_grant", "password_restore", "unknown", ""} {
		invalid := s
		invalid.Kind = kind
		require.False(t, invalid.valid())
	}
	for _, kind := range []string{"ban", "revoke_all", "auth_revision", "password_change"} {
		v := s
		v.Kind = kind
		require.True(t, v.valid())
	}
	v := s
	v.Kind = "role_downgrade"
	require.False(t, v.valid())
	v.SubjectKind = "admin"
	require.True(t, v.valid())
	v = s
	v.Kind = "logout"
	require.False(t, v.valid())
	v.SessionHash = digest([]byte("not a raw session"))
	require.True(t, v.valid())
	v = s
	v.Kind = "vpn_retire"
	v.SubjectKind = "remote_identity"
	require.False(t, v.valid())
	v.RetiredEpoch = 1
	require.True(t, v.valid())
	for _, mutate := range []func(*SecurityIntent){func(v *SecurityIntent) { v.Revision = 0 }, func(v *SecurityIntent) { v.OperationID = "invalid" }, func(v *SecurityIntent) { v.Actor = "" }, func(v *SecurityIntent) { v.Reason = "x\ny" }, func(v *SecurityIntent) { v.RetiredEpoch = -1 }} {
		v = s
		mutate(&v)
		require.False(t, v.valid())
	}
	var calls atomic.Int32
	apply := func(context.Context, SecurityIntent) error { calls.Add(1); return nil }
	errs := make(chan error, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- j.Protect(context.Background(), s, apply, func(context.Context, SecurityIntent, string) error { return nil })
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.EqualValues(t, 8, calls.Load(), "local adapter remains responsible for idempotent operation transaction")
	meta, err := store.Head(t.Context(), s.binding())
	require.NoError(t, err)
	require.NotEmpty(t, meta.CipherHash)
}

type securityOwnerFixture struct {
	epoch, hash string
	deny        bool
	calls       int
}

func (o *securityOwnerFixture) VerifyCompleteSecurityInventory(_ context.Context, epoch, hash string) error {
	o.calls++
	if o.deny || epoch != o.epoch || hash != o.hash {
		return ErrPolicyRequired
	}
	return nil
}

type securitySinkFixture struct {
	held   bool
	epoch  string
	events map[string]SecurityIntent
	calls  int
}

func (s *securitySinkFixture) HoldSecurityRecovery(_ context.Context, epoch string) error {
	s.held = true
	s.epoch = epoch
	return nil
}
func (s *securitySinkFixture) ApplyRestriction(_ context.Context, epoch string, i SecurityIntent) error {
	if !s.held || s.epoch != epoch {
		return ErrPolicyRequired
	}
	s.calls++
	s.events[i.OperationID] = i
	return nil
}
func TestSecurityReplayOfflineOwnerInventoryAndMonotoneRepetition(t *testing.T) {
	j, store, key := securityJournalFixture(t)
	var objects []Envelope
	var inventory []SecurityObject
	for n, kind := range []string{"logout", "revoke_all", "ban", "password_change", "auth_revision", "role_remove", "role_downgrade", "vpn_retire"} {
		s := securityFixture()
		s.Kind = kind
		s.Revision = int64(n + 1)
		if kind == "logout" {
			s.SessionHash = digest([]byte("fixture expired token"))
		}
		if kind == "role_remove" || kind == "role_downgrade" {
			s.SubjectKind = "admin"
		}
		if kind == "vpn_retire" {
			s.SubjectKind = "remote_identity"
			s.RetiredEpoch = 7
		}
		require.NoError(t, j.Protect(t.Context(), s, func(context.Context, SecurityIntent) error { return nil }, func(context.Context, SecurityIntent, string) error { return nil }))
		e, err := store.read(t.Context(), s.binding())
		require.NoError(t, err)
		objects = append(objects, e)
		inventory = append(inventory, SecurityObject{s.OperationID, e.CipherHash()})
	}
	epoch := uuid.NewString()
	hash, err := SecurityInventoryHash(inventory)
	require.NoError(t, err)
	owner := &securityOwnerFixture{epoch: epoch, hash: hash}
	sink := &securitySinkFixture{events: map[string]SecurityIntent{}}
	require.NoError(t, ReplaySecurity(t.Context(), epoch, inventory, objects, key, owner, sink))
	require.True(t, sink.held)
	require.Len(t, sink.events, 8)
	for l, r := 0, len(objects)-1; l < r; l, r = l+1, r-1 {
		objects[l], objects[r] = objects[r], objects[l]
	}
	require.NoError(t, ReplaySecurity(t.Context(), epoch, inventory, objects, key, owner, sink))
	require.Len(t, sink.events, 8)
	// A new restore requires independent owner confirmation of the new epoch.
	require.Error(t, ReplaySecurity(t.Context(), uuid.NewString(), inventory, objects, key, owner, sink))
	require.True(t, sink.held)
	for _, test := range []string{"missing", "duplicate", "tamper", "owner", "unknown"} {
		t.Run(test, func(t *testing.T) {
			inv := append([]SecurityObject(nil), inventory...)
			env := append([]Envelope(nil), objects...)
			o := &securityOwnerFixture{epoch: epoch, hash: hash}
			out := &securitySinkFixture{events: map[string]SecurityIntent{}}
			switch test {
			case "missing":
				env = env[:len(env)-1]
			case "duplicate":
				inv = append(inv, inv[0])
				env = append(env, env[0])
			case "tamper":
				env[0].wire.Payload = append([]byte(nil), env[0].wire.Payload...)
				env[0].wire.Payload[0] ^= 1
			case "owner":
				o.deny = true
			case "unknown":
				bad := securityFixture()
				bad.Kind = "unban"
				raw, err := json.Marshal(bad)
				require.NoError(t, err)
				e, err := j.guard.sealer.Seal(bad.binding(), raw)
				require.NoError(t, err)
				env = []Envelope{e}
				inv = []SecurityObject{{bad.OperationID, e.CipherHash()}}
				o.hash, err = SecurityInventoryHash(inv)
				require.NoError(t, err)
			}
			require.Error(t, ReplaySecurity(t.Context(), epoch, inv, env, key, o, out))
			require.True(t, out.held)
			require.Zero(t, out.calls, "validate entire trusted inventory before any mutation")
		})
	}
}
