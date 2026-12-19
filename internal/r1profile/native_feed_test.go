package r1profile

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"remnawave-fusion/internal/db/v1candidate"
	"strings"
	"testing"
)

func TestCanonicalFeedAdmissionIsPrivateAndShared(t *testing.T) {
	a := canonicalDeviceOwner{feed: true}
	s := v1candidate.DeviceEnforcementScope{OwnerID: "owner", RestoreEpoch: "epoch", CommonCap: 3, Identities: []v1candidate.DeviceIdentityScope{{ID: "one", Epoch: 1, State: "current", Mode: "ordinary"}, {ID: "two", Epoch: 2, State: "current", Mode: "bypass"}}}
	r := v1candidate.DeviceAdmissionRequest{OwnerID: s.OwnerID, RestoreEpoch: s.RestoreEpoch, IdentityID: "one", IdentityEpoch: 1, Reference: "r1_subscription_hwid"}
	require.Error(t, a.VerifyDeviceRequest(t.Context(), s, r))
	require.NoError(t, a.VerifyDeviceEnforcement(t.Context(), s), "configured background worker must be able to apply the same registry without importing a new HWID")
	ctx := context.WithValue(t.Context(), feedAdmissionKey{}, true)
	require.NoError(t, a.VerifyDeviceRequest(ctx, s, r))
	r.IdentityID = "two"
	r.IdentityEpoch = 2
	require.NoError(t, a.VerifyDeviceRequest(ctx, s, r))
	r.OwnerID = "foreign"
	require.Error(t, a.VerifyDeviceRequest(ctx, s, r))
	r.OwnerID = s.OwnerID
	r.ExpectedRegistryRevision++
	require.Error(t, a.VerifyDeviceRequest(ctx, s, r))
	r.ExpectedRegistryRevision--
	s.Identities = s.Identities[:1]
	require.Error(t, a.VerifyDeviceRequest(ctx, s, r))
	require.Error(t, (canonicalDeviceOwner{}).VerifyDeviceEnforcement(ctx, s))
}

func TestCanonicalFeedSQLStartupHeldAndInvalidConfiguration(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true`)
	require.NoError(t, err)
	c := f.cfg
	c.Native = &StockNativeConfig{PanelURL: "https://never-contact.test.invalid", Token: strings.Repeat("t", 32), AcceptedRisk: v1candidate.StockObservationKind, FeedBaseURL: "https://never-contact.test.invalid/api/sub"}
	started, err := NewStartup(t.Context(), c)
	require.NoError(t, err)
	defer started.close()
	require.NotNil(t, started.auth.feed)
	w := httptest.NewRecorder()
	started.handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/sub/"+strings.Repeat("a", 64), nil))
	require.Equal(t, 503, w.Code)
	require.Equal(t, 503, readinessRequest(started).Code)
	c.Native.FeedBaseURL = "http://invalid.test/sub"
	_, err = NewStartup(t.Context(), c)
	require.ErrorIs(t, err, ErrStartup)
}
