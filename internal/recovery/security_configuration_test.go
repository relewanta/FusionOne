package recovery

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestSecurityConfigurationClosesMissingAndTypedNilCapabilities(t *testing.T) {
	_, sealer := keyFixture(t)
	var store *LocalStore
	auth := func(context.Context, SecurityIntent) error { return nil }
	clock := func() time.Time { return securityFixture().CreatedAt }
	for _, g := range []*Guard{nil, {}, {sealer: sealer, store: store, policyRef: "VAULT-01"}, {sealer: sealer, store: flowStore(t)}, {store: flowStore(t), policyRef: "VAULT-01"}} {
		_, err := NewSecurityJournal(g, auth, clock)
		require.ErrorIs(t, err, ErrPolicyRequired)
	}
	var empty SecurityJournal
	apply := func(context.Context, SecurityIntent) error {
		t.Error("missing capability reached mutation")
		return nil
	}
	emergency := func(context.Context, SecurityIntent, string) error {
		t.Error("unconfigured journal attempted emergency")
		return nil
	}
	var absent *SecurityJournal
	require.ErrorIs(t, absent.Protect(t.Context(), securityFixture(), apply, emergency), ErrPolicyRequired)
	require.ErrorIs(t, empty.Protect(t.Context(), securityFixture(), apply, emergency), ErrPolicyRequired)
	var owner *securityOwnerFixture
	sink := &securitySinkFixture{events: map[string]SecurityIntent{}}
	require.ErrorIs(t, ReplaySecurity(t.Context(), uuid.NewString(), nil, nil, nil, owner, sink), ErrPolicyRequired)
	require.False(t, sink.held, "invalid owner capability cannot start a trusted replay")
	var absentSink *securitySinkFixture
	require.ErrorIs(t, ReplaySecurity(t.Context(), uuid.NewString(), nil, nil, nil, &securityOwnerFixture{}, absentSink), ErrPolicyRequired)
}
func TestSecurityJournalUsesOneClockSampleAndCanceledEmergencyIsVisible(t *testing.T) {
	journal, store, _ := securityJournalFixture(t)
	calls := 0
	journal.now = func() time.Time {
		calls++
		if calls > 1 {
			return time.Time{}
		}
		return securityFixture().CreatedAt
	}
	intent := securityFixture()
	require.NoError(t, journal.Protect(t.Context(), intent, func(context.Context, SecurityIntent) error { return nil }, func(context.Context, SecurityIntent, string) error { return nil }))
	require.Equal(t, 1, calls)
	journal.now = func() time.Time { return intent.CreatedAt }
	store.failStage = "security_intent"
	intent.OperationID = uuid.NewString()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	held := false
	err := journal.Protect(ctx, intent, func(context.Context, SecurityIntent) error { t.Error("unconfirmed intent cannot apply"); return nil }, func(local context.Context, _ SecurityIntent, reason string) error {
		require.NoError(t, local.Err())
		_, bounded := local.Deadline()
		require.True(t, bounded)
		require.Equal(t, "pending_external_protection", reason)
		held = true
		return ErrUnconfirmed
	})
	require.ErrorIs(t, err, ErrSecurityPending)
	require.ErrorIs(t, err, ErrUnconfirmed)
	require.True(t, held, "caller cancellation must not erase visible emergency state")
}
