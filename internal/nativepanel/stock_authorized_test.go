package nativepanel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/entitlement"
)

const isolatedPanelOrigin = "https://panel:3443"

func authorizedPanelClient(t *testing.T, origin string) *http.Client {
	t.Helper()
	require.Equal(t, isolatedPanelOrigin, origin, "authorized native tests may target only the owned internal Panel")
	caPath := filepath.Clean(os.Getenv("FUSION_AUTHORIZED_TEST_CA_FILE"))
	require.True(t, filepath.IsAbs(caPath) && strings.HasPrefix(caPath, "/tmp/"))
	pem, err := os.ReadFile(caPath)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(pem))
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	return &http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type loseFirstCreateResponse struct {
	base  http.RoundTripper
	posts int
}

func (r *loseFirstCreateResponse) RoundTrip(req *http.Request) (*http.Response, error) {
	response, err := r.base.RoundTrip(req)
	if err != nil || req.Method != http.MethodPost || req.URL.Path != "/api/users" || r.posts != 0 {
		return response, err
	}
	r.posts++
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	return nil, io.ErrUnexpectedEOF // The isolated stock Panel has already handled the POST.
}

func TestAuthorizedStockObservation(t *testing.T) {
	if os.Getenv("FUSION_AUTHORIZED_TEST_PANEL") != "1" {
		t.Skip("explicit owned TEST controller only")
	}
	var in struct {
		Token   string
		Origin  string
		Binding Binding
		Squad   string
		Expiry  time.Time
	}
	require.NoError(t, json.NewDecoder(io.LimitReader(os.Stdin, 16384)).Decode(&in))
	require.True(t, strings.HasPrefix(in.Binding.Username, "fusion-r1-test-"))
	require.True(t, validBinding(in.Binding))
	require.True(t, in.Expiry.After(time.Now()) && in.Expiry.Before(time.Now().Add(11*time.Minute)))
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	hc := authorizedPanelClient(t, in.Origin)
	client, err := remapi.NewClient(in.Origin, remapi.StaticToken{Token: in.Token}, remapi.WithClient(hc))
	require.NoError(t, err)
	backend, err := NewBackend(remapi.NewClientExt(client))
	require.NoError(t, err)
	driver, err := NewStockDriver(backend, func(context.Context, v1candidate.VPNWriteScope) (Binding, error) { return in.Binding, nil }, time.Now, v1candidate.StockObservationKind)
	require.NoError(t, err)
	s := v1candidate.VPNWriteScope{OwnerID: uuid.NewString(), IdentityID: uuid.NewString(), AttemptID: uuid.NewString(), LeaseToken: uuid.NewString(), RestoreEpoch: uuid.NewString(), IdentityEpoch: 1, Generation: 1, StartedAt: time.Now().UTC().Truncate(time.Microsecond)}
	devices, quota := int64(1), int64(1_000_000)
	s.Desired = v1candidate.VPNDesired{OwnerID: s.OwnerID, Mode: in.Binding.Mode, IdentityEpoch: 1, RestoreEpoch: s.RestoreEpoch, Native: v1candidate.VPNNativeTarget{Enabled: true, Devices: &devices, Expiry: &in.Expiry, Squads: []string{in.Squad}, TrafficLimitBytes: &quota, TrafficStrategy: "NO_RESET"}}
	c, err := driver.Write(ctx, s)
	require.NoError(t, err)
	require.NoError(t, driver.VerifyCompletion(s, c))
	require.True(t, c.TerminalAt.IsZero())
	t.Log("stock SDK enable + bounded exact observations: PASS; terminal ACK=false")
	id := entitlement.FeedIdentity{ID: s.IdentityID, Mode: in.Binding.Mode, Epoch: 1, RemoteRef: "owned-test-only"}
	targets, err := backend.reader.SubscriptionTargets(in.Origin+"/api/sub", func(context.Context, entitlement.FeedIdentity) (FeedBinding, error) {
		return FeedBinding{Identity: id, Panel: in.Binding}, nil
	})
	require.NoError(t, err)
	target, err := targets(ctx, id)
	require.NoError(t, err)
	credentials, err := backend.reader.ReadCredentials(ctx, in.Binding)
	require.NoError(t, err)
	require.True(t, target == in.Origin+"/api/sub/"+credentials.SubscriptionKey(), "target must match the owned credential; values omitted")
	t.Log("identity-bound concrete feed target: PASS; credentials omitted; issuance/data plane UNRUN")
	s.AttemptID = uuid.NewString()
	s.StartedAt = time.Now().UTC().Truncate(time.Microsecond)
	s.Desired.Native = v1candidate.VPNNativeTarget{}
	c, err = driver.Write(ctx, s)
	require.NoError(t, err)
	require.NoError(t, driver.VerifyCompletion(s, c))
	require.True(t, c.TerminalAt.IsZero())
	t.Log("stock SDK disable + bounded exact observations: PASS; Node revoke UNRUN")
}

// Exercises the existing disabled provisioner and its persisted numeric reference
// with the new stock worker. The controller supplies one fresh owned scope and
// verifies absence before this test; only that account may be created/updated.
func TestAuthorizedProvisionedStock(t *testing.T) {
	if os.Getenv("FUSION_AUTHORIZED_TEST_PANEL") != "1" {
		t.Skip("explicit owned TEST controller only")
	}
	var in struct {
		Token  string
		Origin string
		Scope  v1candidate.CredentialProvisionScope
		Squad  string
		Expiry time.Time
	}
	require.NoError(t, json.NewDecoder(io.LimitReader(os.Stdin, 16384)).Decode(&in))
	require.True(t, in.Expiry.After(time.Now()) && in.Expiry.Before(time.Now().Add(11*time.Minute)))
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	hc := authorizedPanelClient(t, in.Origin)
	faultTransport := &loseFirstCreateResponse{base: hc.Transport}
	faultClient := *hc
	faultClient.Transport = faultTransport
	config := v1candidate.CredentialHTTPConfig{Origin: in.Origin, Client: &faultClient, Token: func(context.Context) (string, error) { return in.Token, nil }, Now: time.Now, DisabledTTL: time.Minute, Approve: func(_ context.Context, method string) error {
		if method != http.MethodGet && method != http.MethodPost && method != "disabled_unique_create_contract" {
			return v1candidate.ErrVPNUnavailable
		}
		return nil
	}}
	provider, err := v1candidate.NewRemnawaveCredentialProvisioner(config)
	require.NoError(t, err)
	_, err = provider.EnsureDisabled(ctx, in.Scope)
	require.ErrorIs(t, err, v1candidate.ErrVPNUnknown, "the create committed remotely, but its response was intentionally lost")
	require.Equal(t, 1, faultTransport.posts)
	// A fresh provider resolves the source-derived username by GET and cannot
	// create a second Panel identity after an unknown first response.
	config.Client = hc
	provider, err = v1candidate.NewRemnawaveCredentialProvisioner(config)
	require.NoError(t, err)
	created, err := provider.EnsureDisabled(ctx, in.Scope)
	require.NoError(t, err)
	require.NoError(t, provider.VerifyDisabled(in.Scope, created))
	require.Equal(t, 1, faultTransport.posts, "unknown create must resolve through readback, never duplicate POST")
	t.Log("stock create response lost -> unique-source GET readback: PASS; exactly one POST")
	identity := entitlement.FeedIdentity{ID: in.Scope.IdentityID, Epoch: in.Scope.Epoch, Mode: in.Scope.Mode, RemoteRef: created.RemoteRef}
	binding, err := ProvisionedBinding(identity)
	require.NoError(t, err)
	client, err := remapi.NewClient(in.Origin, remapi.StaticToken{Token: in.Token}, remapi.WithClient(hc))
	require.NoError(t, err)
	backend, err := NewBackend(remapi.NewClientExt(client))
	require.NoError(t, err)
	driver, err := NewStockDriver(backend, func(context.Context, v1candidate.VPNWriteScope) (Binding, error) { return binding, nil }, time.Now, v1candidate.StockObservationKind)
	require.NoError(t, err)
	s := v1candidate.VPNWriteScope{OwnerID: in.Scope.OwnerID, IdentityID: in.Scope.IdentityID, AttemptID: uuid.NewString(), LeaseToken: uuid.NewString(), RestoreEpoch: in.Scope.RestoreEpoch, IdentityEpoch: in.Scope.Epoch, Generation: 1, StartedAt: time.Now().UTC().Truncate(time.Microsecond)}
	devices := int64(1)
	target := v1candidate.VPNNativeTarget{Enabled: true, Devices: &devices, Expiry: &in.Expiry, Squads: []string{in.Squad}}
	if in.Scope.Mode == "bypass" {
		quota := int64(1_000_000)
		target.TrafficLimitBytes = &quota
		target.TrafficStrategy = "NO_RESET"
	}
	s.Desired = v1candidate.VPNDesired{OwnerID: s.OwnerID, IdentityEpoch: s.IdentityEpoch, RestoreEpoch: s.RestoreEpoch, Mode: in.Scope.Mode, RemoteRef: created.RemoteRef, Native: target}
	c, err := driver.Write(ctx, s)
	require.NoError(t, err)
	require.NoError(t, driver.VerifyCompletion(s, c))
	require.True(t, c.TerminalAt.IsZero())
	t.Log("existing disabled provisioner -> numeric identity binding -> exact stock activation: PASS; no terminal ACK")
	s.AttemptID = uuid.NewString()
	s.StartedAt = time.Now().UTC().Truncate(time.Microsecond)
	s.Desired.Native = v1candidate.VPNNativeTarget{}
	c, err = driver.Write(ctx, s)
	require.NoError(t, err)
	require.NoError(t, driver.VerifyCompletion(s, c))
	t.Log("stock disable observation: PASS; physical connection/revoke remains UNRUN")
}
