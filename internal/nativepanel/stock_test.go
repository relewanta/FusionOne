package nativepanel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
)

func TestStockDriverObservationUnknownAndRestart(t *testing.T) {
	var mu sync.Mutex
	user := fixtureUser()
	patches, lost := 0, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "PATCH" {
			patches++
			if lost {
				w.WriteHeader(502)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"response": user})
	}))
	defer server.Close()
	client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	b, err := NewBackend(remapi.NewClientExt(client))
	require.NoError(t, err)
	now := time.Date(2028, 3, 1, 0, 0, 1, 0, time.UTC)
	binding := Binding{ID: user.ID, Username: user.Username, Mode: "bypass"}
	source := func(context.Context, v1candidate.VPNWriteScope) (Binding, error) { return binding, nil }
	_, err = NewStockDriver(b, source, func() time.Time { return now }, "")
	require.Error(t, err)
	d, err := NewStockDriver(b, source, func() time.Time { return now }, v1candidate.StockObservationKind)
	require.NoError(t, err)
	s := v1candidate.VPNWriteScope{OwnerID: uuid.NewString(), IdentityID: uuid.NewString(), AttemptID: uuid.NewString(), LeaseToken: uuid.NewString(), RestoreEpoch: uuid.NewString(), IdentityEpoch: 1, Generation: 1, StartedAt: now.Add(-time.Second)}
	s.Desired = v1candidate.VPNDesired{OwnerID: s.OwnerID, IdentityEpoch: 1, RestoreEpoch: s.RestoreEpoch, Mode: "bypass", RegistryRevision: 1, RegistryHash: "registry", Native: targetFor(user)}
	c, err := d.Write(t.Context(), s)
	require.NoError(t, err)
	require.True(t, c.TerminalAt.IsZero(), "stock observation must never mint terminal ACK")
	require.Equal(t, now, c.StockObservedAt)
	require.NoError(t, d.VerifyCompletion(s, c))
	changed := c
	changed.RegistryRevision++
	require.Error(t, d.VerifyCompletion(s, changed))
	other := s
	other.AttemptID = uuid.NewString()
	require.Error(t, d.VerifyCompletion(other, c))
	restarted, err := NewStockDriver(b, source, func() time.Time { return now }, v1candidate.StockObservationKind)
	require.NoError(t, err)
	require.Error(t, restarted.VerifyCompletion(s, c), "a new process cannot fabricate an old callback receipt")
	_, err = restarted.Resolve(t.Context(), s)
	require.ErrorIs(t, err, v1candidate.ErrVPNUnknown)
	mu.Lock()
	require.Equal(t, 1, patches)
	lost = true
	mu.Unlock()
	_, err = d.Write(t.Context(), s)
	require.ErrorIs(t, err, ErrWriteUnknown)
	var diagnostic v1candidate.VPNDiagnostic
	require.True(t, errors.As(err, &diagnostic))
	require.Equal(t, v1candidate.VPNDiagnostic("native_patch_unknown"), diagnostic)
	_, err = d.Resolve(t.Context(), s)
	require.ErrorIs(t, err, v1candidate.ErrVPNUnknown)
	mu.Lock()
	require.Equal(t, 2, patches)
	mu.Unlock()
	s.Desired.RecoveryHold = true
	_, err = d.Write(t.Context(), s)
	require.ErrorIs(t, err, ErrBinding)
	mu.Lock()
	require.Equal(t, 2, patches)
	mu.Unlock()
}

func TestStockDriverTimedOutPatchIsNotRetried(t *testing.T) {
	var patches atomic.Int32
	started := make(chan struct{})
	finish := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PATCH" {
			patches.Add(1)
			_, _ = io.Copy(io.Discard, r.Body)
			close(started)
			select {
			case <-r.Context().Done():
			case <-finish:
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"response": fixtureUser()})
	}))
	defer server.Close()
	defer close(finish)
	client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	b, err := NewBackend(remapi.NewClientExt(client))
	require.NoError(t, err)
	binding := Binding{ID: 42, Username: "u_fixture", Mode: "bypass"}
	d, err := NewStockDriver(b, func(context.Context, v1candidate.VPNWriteScope) (Binding, error) { return binding, nil }, time.Now, v1candidate.StockObservationKind)
	require.NoError(t, err)
	s := v1candidate.VPNWriteScope{OwnerID: uuid.NewString(), IdentityID: uuid.NewString(), AttemptID: uuid.NewString(), RestoreEpoch: uuid.NewString(), IdentityEpoch: 1, StartedAt: time.Now()}
	s.Desired = v1candidate.VPNDesired{OwnerID: s.OwnerID, IdentityEpoch: 1, RestoreEpoch: s.RestoreEpoch, Mode: "bypass", Native: targetFor(fixtureUser())}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, e := d.Write(ctx, s); done <- e }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("PATCH did not start")
	}
	require.ErrorIs(t, <-done, ErrWriteUnknown)
	_, err = d.Resolve(t.Context(), s)
	require.ErrorIs(t, err, v1candidate.ErrVPNUnknown)
	require.EqualValues(t, 1, patches.Load(), "deadline does not authorize retry or terminal receipt")
}

func TestStockDriverPreflightFailuresAreCategorizedAndNeverPatch(t *testing.T) {
	for _, tc := range []struct {
		name, diagnostic string
		status           int
	}{
		{name: "panel unavailable", status: http.StatusServiceUnavailable, diagnostic: "panel_read_http_503"},
		{name: "authorization rejected", status: http.StatusUnauthorized, diagnostic: "panel_read_authorization_401"},
		{name: "forbidden", status: http.StatusForbidden, diagnostic: "panel_read_authorization_403"},
		{name: "panel internal error", status: http.StatusInternalServerError, diagnostic: "panel_read_http_500"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := fixtureUser()
			var patches atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPatch {
					patches.Add(1)
					t.Errorf("PATCH must not be sent when the preflight GET fails")
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, `{"message":"PRIVATE PANEL RESPONSE BODY"}`)
			}))
			defer server.Close()
			client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
			require.NoError(t, err)
			backend, err := NewBackend(remapi.NewClientExt(client))
			require.NoError(t, err)
			binding := Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}
			driver, err := NewStockDriver(backend, func(context.Context, v1candidate.VPNWriteScope) (Binding, error) { return binding, nil }, time.Now, v1candidate.StockObservationKind)
			require.NoError(t, err)
			scope := v1candidate.VPNWriteScope{OwnerID: uuid.NewString(), IdentityID: uuid.NewString(), AttemptID: uuid.NewString(), RestoreEpoch: uuid.NewString(), IdentityEpoch: 1, Generation: 1, StartedAt: time.Now()}
			scope.Desired = v1candidate.VPNDesired{OwnerID: scope.OwnerID, IdentityEpoch: 1, RestoreEpoch: scope.RestoreEpoch, Mode: "bypass", Native: targetFor(u)}
			_, err = driver.Write(t.Context(), scope)
			require.ErrorIs(t, err, ErrPreflightNotDispatched)
			var diagnostic v1candidate.VPNDiagnostic
			require.True(t, errors.As(err, &diagnostic))
			require.Equal(t, v1candidate.VPNDiagnostic(tc.diagnostic), diagnostic)
			require.NotContains(t, err.Error(), "PRIVATE PANEL RESPONSE BODY")
			require.Zero(t, patches.Load())
		})
	}

	t.Run("timeout", func(t *testing.T) {
		u := fixtureUser()
		var patches atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch {
				patches.Add(1)
				return
			}
			<-r.Context().Done()
		}))
		defer server.Close()
		client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
		require.NoError(t, err)
		backend, err := NewBackend(remapi.NewClientExt(client))
		require.NoError(t, err)
		binding := Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}
		driver, err := NewStockDriver(backend, func(context.Context, v1candidate.VPNWriteScope) (Binding, error) { return binding, nil }, time.Now, v1candidate.StockObservationKind)
		require.NoError(t, err)
		scope := v1candidate.VPNWriteScope{OwnerID: uuid.NewString(), IdentityID: uuid.NewString(), AttemptID: uuid.NewString(), RestoreEpoch: uuid.NewString(), IdentityEpoch: 1, Generation: 1, StartedAt: time.Now()}
		scope.Desired = v1candidate.VPNDesired{OwnerID: scope.OwnerID, IdentityEpoch: 1, RestoreEpoch: scope.RestoreEpoch, Mode: "bypass", Native: targetFor(u)}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		_, err = driver.Write(ctx, scope)
		require.ErrorIs(t, err, ErrPreflightNotDispatched)
		var diagnostic v1candidate.VPNDiagnostic
		require.True(t, errors.As(err, &diagnostic))
		require.Equal(t, v1candidate.VPNDiagnostic("panel_read_timeout"), diagnostic)
		require.Zero(t, patches.Load())
	})
}

func TestStockDriverResolveCurrentUsesOnlyExactPanelReads(t *testing.T) {
	u := fixtureUser()
	var patches, reads atomic.Int32
	var hwidPresent atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			patches.Add(1)
		}
		if r.Method == http.MethodGet {
			reads.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/hwid/devices/42" {
			devices := []remapi.Device{}
			if hwidPresent.Load() {
				devices = append(devices, remapi.Device{UserId: u.ID, Hwid: "fixture-foreign-hwid", CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt})
			}
			_ = json.NewEncoder(w).Encode(remapi.HwidDevicesResponse{Response: remapi.HwidDevicesQuery{Total: len(devices), Devices: devices}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"response": u})
	}))
	defer server.Close()
	client, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "LOCAL-ONLY"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	b, err := NewBackend(remapi.NewClientExt(client))
	require.NoError(t, err)
	binding := Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}
	d, err := NewStockDriver(b, func(context.Context, v1candidate.VPNWriteScope) (Binding, error) { return binding, nil }, time.Now, v1candidate.StockObservationKind)
	require.NoError(t, err)
	s := v1candidate.VPNWriteScope{OwnerID: uuid.NewString(), IdentityID: uuid.NewString(), AttemptID: uuid.NewString(), RestoreEpoch: uuid.NewString(), IdentityEpoch: 3, Generation: 9, StartedAt: time.Now().Add(-time.Second)}
	s.Desired = v1candidate.VPNDesired{OwnerID: s.OwnerID, IdentityEpoch: 3, RestoreEpoch: s.RestoreEpoch, Mode: "bypass", Native: targetFor(u)}
	current := s.Desired
	completion, err := d.ResolveCurrent(t.Context(), s, current)
	require.NoError(t, err)
	require.Equal(t, v1candidate.StockObservationKind, completion.Kind)
	require.True(t, completion.TerminalAt.IsZero())
	require.True(t, completion.ReadbackKnown)
	require.NoError(t, d.VerifyCompletion(s, completion))
	require.GreaterOrEqual(t, reads.Load(), int32(2))
	require.Zero(t, patches.Load(), "reconciliation must never repeat an ambiguous PATCH")

	current.Native.Expiry = func() *time.Time { v := u.ExpireAt.Add(time.Minute); return &v }()
	_, err = d.ResolveCurrent(t.Context(), s, current)
	require.ErrorIs(t, err, ErrObservation, "nonmatching current state stays unresolved")
	require.Zero(t, patches.Load())

	d, err = d.WithHWIDRegistry(func(context.Context, v1candidate.VPNWriteScope) ([]string, error) { return nil, nil })
	require.NoError(t, err)
	hwidPresent.Store(true)
	_, err = d.ResolveCurrent(t.Context(), s, s.Desired)
	require.ErrorIs(t, err, v1candidate.VPNDiagnostic("native_panel_state_conflict"), "a matching user record cannot confirm an unchecked registry")
	hwidPresent.Store(false)
	completion, err = d.ResolveCurrent(t.Context(), s, s.Desired)
	require.NoError(t, err)
	require.NoError(t, d.VerifyCompletion(s, completion))
	require.Zero(t, patches.Load())
}

func TestStockDriverRegistryFailureHasSafeDiagnostic(t *testing.T) {
	u := fixtureUser()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("registry failure must not contact Panel") }))
	defer srv.Close()
	client, err := remapi.NewClient(srv.URL, remapi.StaticToken{Token: "TEST"}, remapi.WithClient(srv.Client()))
	require.NoError(t, err)
	backend, err := NewBackend(remapi.NewClientExt(client))
	require.NoError(t, err)
	binding := Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}
	d, err := NewStockDriver(backend, func(context.Context, v1candidate.VPNWriteScope) (Binding, error) { return binding, nil }, time.Now, v1candidate.StockObservationKind)
	require.NoError(t, err)
	d, err = d.WithHWIDRegistry(func(context.Context, v1candidate.VPNWriteScope) ([]string, error) {
		return nil, errors.New("private credential fixture")
	})
	require.NoError(t, err)
	s := v1candidate.VPNWriteScope{OwnerID: uuid.NewString(), IdentityEpoch: 1, RestoreEpoch: uuid.NewString(), StartedAt: time.Now()}
	s.Desired = v1candidate.VPNDesired{OwnerID: s.OwnerID, IdentityEpoch: 1, RestoreEpoch: s.RestoreEpoch, Mode: "bypass", Native: targetFor(u)}
	_, err = d.Write(t.Context(), s)
	var diagnostic v1candidate.VPNDiagnostic
	require.True(t, errors.As(err, &diagnostic))
	require.Equal(t, v1candidate.VPNDiagnostic("native_hwid_registry"), diagnostic)
	require.NotContains(t, err.Error(), "private credential fixture")
}

func TestStockDriverRejectsInvalidExpiryBeforeHWIDOrPatch(t *testing.T) {
	u := fixtureUser()
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("invalid target contacted Panel") }))
	defer srv.Close()
	client, err := remapi.NewClient(srv.URL, remapi.StaticToken{Token: "TEST"}, remapi.WithClient(srv.Client()))
	require.NoError(t, err)
	backend, err := NewMillisecondBackend(remapi.NewClientExt(client))
	require.NoError(t, err)
	binding := Binding{ID: u.ID, Username: u.Username, Mode: "bypass"}
	d, err := NewStockDriver(backend, func(context.Context, v1candidate.VPNWriteScope) (Binding, error) { return binding, nil }, time.Now, v1candidate.StockObservationKind)
	require.NoError(t, err)
	d, err = d.WithHWIDRegistry(func(context.Context, v1candidate.VPNWriteScope) ([]string, error) {
		t.Error("registry called before validation")
		return nil, nil
	})
	require.NoError(t, err)
	s := v1candidate.VPNWriteScope{OwnerID: uuid.NewString(), IdentityEpoch: 1, RestoreEpoch: uuid.NewString(), StartedAt: time.Now()}
	target := targetFor(u)
	invalid := u.ExpireAt.Add(time.Microsecond)
	target.Expiry = &invalid
	s.Desired = v1candidate.VPNDesired{OwnerID: s.OwnerID, IdentityEpoch: 1, RestoreEpoch: s.RestoreEpoch, Mode: "bypass", Native: target}
	_, err = d.Write(t.Context(), s)
	require.ErrorIs(t, err, ErrTarget)
	var diagnostic v1candidate.VPNDiagnostic
	require.True(t, errors.As(err, &diagnostic))
	require.Equal(t, v1candidate.VPNDiagnostic("native_target_invalid"), diagnostic)
}
