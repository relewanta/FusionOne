package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/entitlement"
)

// Synthetic admission callback for service-only tests, never native proof.
func allowFeedAdmissionFixture(context.Context, string, string) error { return nil }

type feedFixtureTokens struct {
	revoked bool
	owner   uuid.UUID
}

func (t *feedFixtureTokens) SubscriptionOwner(context.Context, string) (uuid.UUID, error) {
	if t.revoked {
		return uuid.Nil, sql.ErrNoRows
	}
	return t.owner, nil
}
func TestR1CombinedFeedCacheRechecksRightsRevisionAndNeverTrims(t *testing.T) {
	now := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	owner := uuid.New()
	token := strings.Repeat("a", 64)
	headers := http.Header{"X-Hwid": {"test-device-123"}}
	var unavailable atomic.Bool
	var changedInFlight atomic.Bool
	var revision atomic.Value
	revision.Store(strings.Repeat("1", 64))
	denied := false
	expiry := now.Add(time.Hour)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sub/bypass" && unavailable.Load() {
			w.WriteHeader(503)
			return
		}
		if changedInFlight.Load() {
			revision.Store(strings.Repeat("3", 64))
		}
		link := "vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@direct.example.test:443#Direct\n"
		if r.URL.Path == "/sub/bypass" {
			link = "vless://bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb@bypass.example.test:443#Bypass\n"
		}
		w.Write([]byte(link))
	}))
	defer server.Close()
	tokens := &feedFixtureTokens{owner: owner}
	s := NewUnifiedSubscriptionService(nil, &config.Config{SubBaseURL: server.URL + "/sub"})
	s.client = server.Client()
	s.r1 = &r1FeedAccess{admit: allowFeedAdmissionFixture, tokens: tokens, now: func() time.Time { return now }, targets: func(_ context.Context, i entitlement.FeedIdentity) (string, error) {
		return server.URL + "/sub/" + i.ID, nil
	}, snapshot: func(context.Context, string, string) (entitlement.FeedSnapshot, error) {
		if denied {
			return entitlement.FeedSnapshot{}, ErrSubscriptionUnavailable
		}
		return entitlement.FeedSnapshot{OwnerID: owner.String(), Revision: revision.Load().(string), ExpiresAt: expiry, Identities: []entitlement.FeedIdentity{{ID: "bypass", Mode: "bypass", NativeEnabled: true}, {ID: "direct", Mode: "ordinary", NativeEnabled: true}}}, nil
	}}
	first, err := s.Response(context.Background(), token, headers)
	require.NoError(t, err)
	require.Contains(t, string(first.Body), "Direct")
	require.Contains(t, string(first.Body), "Bypass")
	original := append([]byte(nil), first.Body...)
	first.Body[0] = '!'
	unavailable.Store(true)
	cached, err := s.Response(context.Background(), token, headers)
	require.NoError(t, err)
	require.Equal(t, original, cached.Body, "caller cannot mutate cache")
	now = now.Add(31 * time.Second)
	_, err = s.Response(context.Background(), token, headers)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable, "complete cache expires after30s")
	revision.Store(strings.Repeat("2", 64))
	_, err = s.Response(context.Background(), token, headers)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable, "no old complete cache at a new revision")
	denied = true
	_, err = s.Response(context.Background(), token, headers)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	denied = false
	unavailable.Store(false)
	changedInFlight.Store(true)
	_, err = s.Response(context.Background(), token, headers)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable, "rights changed during fetch")
	changedInFlight.Store(false)
	tokens.revoked = true
	_, err = s.Response(context.Background(), token, headers)
	require.ErrorIs(t, err, ErrSubscriptionNotFound)
}

func TestR1StandardFeedOmitsOnlyCanonicallyDisabledBypass(t *testing.T) {
	owner := uuid.New()
	now := time.Now().UTC()
	var bypassRequests, ordinaryRequests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sub/ordinary":
			ordinaryRequests.Add(1)
			_, _ = w.Write([]byte("vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@direct.example.test:443#Direct\n"))
		case "/sub/bypass":
			bypassRequests.Add(1)
			w.Header().Set("X-Hwid-Max-Devices-Reached", "true")
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	token := strings.Repeat("a", 64)
	s := NewUnifiedSubscriptionService(nil, &config.Config{SubBaseURL: server.URL + "/sub"})
	s.client = server.Client()
	s.r1 = &r1FeedAccess{
		admit:  allowFeedAdmissionFixture,
		tokens: &feedFixtureTokens{owner: owner},
		now:    func() time.Time { return now },
		targets: func(_ context.Context, identity entitlement.FeedIdentity) (string, error) {
			return server.URL + "/sub/" + identity.Mode, nil
		},
		snapshot: func(context.Context, string, string) (entitlement.FeedSnapshot, error) {
			return entitlement.FeedSnapshot{
				OwnerID: owner.String(), Revision: strings.Repeat("1", 64), ExpiresAt: now.Add(time.Hour),
				Identities: []entitlement.FeedIdentity{
					{ID: "bypass", Mode: "bypass", NativeEnabled: false},
					{ID: "ordinary", Mode: "ordinary", NativeEnabled: true},
				},
			}, nil
		},
	}
	response, err := s.Response(t.Context(), token, http.Header{"X-Hwid": {"test-device-123"}})
	require.NoError(t, err)
	require.Contains(t, string(response.Body), "Direct")
	require.NotContains(t, string(response.Body), "Bypass")
	require.EqualValues(t, 1, ordinaryRequests.Load())
	require.Zero(t, bypassRequests.Load(), "disabled native bypass must not reject a valid Standard feed")

	// Ordinary is never optional. An absent/disabled entitlement cannot become
	// a bypass-only feed even if the bypass Panel profile is healthy.
	s.r1.snapshot = func(context.Context, string, string) (entitlement.FeedSnapshot, error) {
		return entitlement.FeedSnapshot{
			OwnerID: owner.String(), Revision: strings.Repeat("2", 64), ExpiresAt: now.Add(time.Hour),
			Identities: []entitlement.FeedIdentity{
				{ID: "bypass", Mode: "bypass", NativeEnabled: true},
				{ID: "ordinary", Mode: "ordinary", NativeEnabled: false},
			},
		}, nil
	}
	response, err = s.Response(t.Context(), token, http.Header{"X-Hwid": {"another-device-123"}})
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	require.Nil(t, response)
	require.EqualValues(t, 1, ordinaryRequests.Load(), "disabled ordinary fails before upstream reads")
}

func TestR1SubscriptionHWIDBoundaryAndNormalization(t *testing.T) {
	for _, value := range []string{strings.Repeat("a", 10), strings.Repeat("Z", 64), "device-123=ABC"} {
		original := http.Header{"x-hwid": {value}, "User-Agent": {"test-client"}}
		normalized, err := subscriptionHWIDHeaders(original)
		require.NoError(t, err)
		require.Equal(t, value, normalized.Get("X-Hwid"))
		require.Equal(t, "test-client", normalized.Get("User-Agent"))
		require.NotContains(t, normalized, "x-hwid")
		normalized.Set("X-Hwid", "changed")
		require.Equal(t, value, original["x-hwid"][0], "normalization must not mutate caller headers")
	}
}

func TestR1SubscriptionRejectsInvalidHWIDBeforeSourcesAndCache(t *testing.T) {
	var requests, snapshots atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("X-Hwid") != "test-device-123" {
			t.Error("both upstream identities must receive the validated HWID")
			w.WriteHeader(400)
			return
		}
		w.Write([]byte("vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@node.example.test:443#test\n"))
	}))
	defer server.Close()
	now := time.Now()
	owner := uuid.New()
	s := NewUnifiedSubscriptionService(nil, &config.Config{SubBaseURL: server.URL + "/sub"})
	s.client = server.Client()
	s.r1 = &r1FeedAccess{admit: allowFeedAdmissionFixture, tokens: &feedFixtureTokens{owner: owner}, now: func() time.Time { return now },
		targets: func(_ context.Context, i entitlement.FeedIdentity) (string, error) {
			return server.URL + "/sub/" + i.Mode, nil
		},
		snapshot: func(context.Context, string, string) (entitlement.FeedSnapshot, error) {
			snapshots.Add(1)
			return entitlement.FeedSnapshot{OwnerID: owner.String(), Revision: strings.Repeat("1", 64), ExpiresAt: now.Add(time.Hour),
				Identities: []entitlement.FeedIdentity{{Mode: "bypass", NativeEnabled: true}, {Mode: "ordinary", NativeEnabled: true}}}, nil
		}}
	token := strings.Repeat("a", 64)
	_, err := s.Response(t.Context(), token, http.Header{"x-hwid": {"test-device-123"}})
	require.NoError(t, err, "single noncanonical header is normalized for both real fetches")
	require.EqualValues(t, 2, requests.Load())
	require.NotEmpty(t, s.cache, "prime complete cache before invalid requests")
	before := snapshots.Load()
	for name, headers := range map[string]http.Header{
		"missing": nil, "empty_values": {"X-Hwid": nil}, "empty": {"X-Hwid": {""}},
		"short": {"X-Hwid": {strings.Repeat("a", 9)}}, "long": {"X-Hwid": {strings.Repeat("a", 65)}},
		"spaces": {"X-Hwid": {" test-device-123"}}, "unicode": {"X-Hwid": {"телефон-123456"}},
		"newline": {"X-Hwid": {"test-device-123\n"}}, "comma": {"X-Hwid": {"test-device-123,other-device-123"}},
		"duplicate_values": {"X-Hwid": {"test-device-123", "test-device-123"}},
		"duplicate_names":  {"X-Hwid": {"test-device-123"}, "x-hwid": {"test-device-123"}},
	} {
		t.Run(name, func(t *testing.T) {
			response, err := s.Response(t.Context(), token, headers)
			require.ErrorIs(t, err, ErrSubscriptionUnavailable)
			require.Nil(t, response, "a primed complete cache cannot bypass HWID validation")
		})
	}
	require.Equal(t, before, snapshots.Load(), "invalid claims never reach canonical rights lookup")
	require.EqualValues(t, 2, requests.Load(), "invalid claims never reach either upstream")
}

func TestR1SubscriptionRechecksCanonicalHWIDBeforeCachedOrFetchedIssuance(t *testing.T) {
	var allowed, revokeDuringFetch atomic.Bool
	var requests atomic.Int32
	allowed.Store(true)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/sub/bypass" && revokeDuringFetch.Load() {
			allowed.Store(false)
		}
		w.Write([]byte("vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@node.example.test:443#test\n"))
	}))
	defer server.Close()
	owner := uuid.New()
	now := time.Now()
	hash := sha256.Sum256([]byte("test-device-123"))
	expectedHash := hex.EncodeToString(hash[:])
	s := NewUnifiedSubscriptionService(nil, &config.Config{SubBaseURL: server.URL + "/sub"})
	s.client = server.Client()
	s.r1 = &r1FeedAccess{admit: allowFeedAdmissionFixture, tokens: &feedFixtureTokens{owner: owner}, now: func() time.Time { return now },
		targets: func(_ context.Context, i entitlement.FeedIdentity) (string, error) {
			return server.URL + "/sub/" + i.Mode, nil
		},
		snapshot: func(_ context.Context, actualOwner, hwidHash string) (entitlement.FeedSnapshot, error) {
			if !allowed.Load() || actualOwner != owner.String() || hwidHash != expectedHash {
				return entitlement.FeedSnapshot{}, ErrSubscriptionUnavailable
			}
			return entitlement.FeedSnapshot{OwnerID: actualOwner, Revision: strings.Repeat("1", 64), ExpiresAt: now.Add(time.Hour),
				Identities: []entitlement.FeedIdentity{{Mode: "bypass", NativeEnabled: true}, {Mode: "ordinary", NativeEnabled: true}}}, nil
		}}
	token := strings.Repeat("a", 64)
	headers := http.Header{"X-Hwid": {"test-device-123"}}
	_, err := s.Response(t.Context(), token, headers)
	require.NoError(t, err)
	require.NotEmpty(t, s.cache)
	allowed.Store(false)
	response, err := s.Response(t.Context(), token, headers)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	require.Nil(t, response)
	require.EqualValues(t, 2, requests.Load(), "revocation must win before cached credentials or upstream calls")
	allowed.Store(true)
	_, err = s.Response(t.Context(), token, http.Header{"X-Hwid": {"unknown-device-123"}})
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	require.EqualValues(t, 2, requests.Load())
	revokeDuringFetch.Store(true)
	response, err = s.Response(t.Context(), token, headers)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	require.Nil(t, response, "registration must still be current after both upstream reads")
	require.EqualValues(t, 4, requests.Load())
}

func TestR1SubscriptionAdmissionIsRequiredBeforeSnapshotOrUpstreamAndOnlyOnce(t *testing.T) {
	var calls atomic.Int32
	owner := uuid.New()
	now := time.Now()
	token := strings.Repeat("a", 64)
	expected := sha256.Sum256([]byte("test-device-123"))
	s := NewUnifiedSubscriptionService(nil, &config.Config{})
	s.r1 = &r1FeedAccess{tokens: &feedFixtureTokens{owner: owner}, now: func() time.Time { return now },
		snapshot: func(context.Context, string, string) (entitlement.FeedSnapshot, error) {
			t.Error("denied admission must not reach snapshot")
			return entitlement.FeedSnapshot{}, ErrSubscriptionUnavailable
		}}
	headers := http.Header{"X-Hwid": {"test-device-123"}}
	_, err := s.Response(t.Context(), token, headers)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable, "missing binding is closed")
	s.r1.admit = func(_ context.Context, actualOwner, hash string) error {
		calls.Add(1)
		require.Equal(t, owner.String(), actualOwner)
		require.Equal(t, hex.EncodeToString(expected[:]), hash)
		return ErrSubscriptionUnavailable
	}
	_, err = s.Response(t.Context(), token, headers)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	require.EqualValues(t, 1, calls.Load())
	var outage atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if outage.Load() {
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte("vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@node.example.test:443#test\n"))
	}))
	defer server.Close()
	s.cfg.SubBaseURL = server.URL + "/sub"
	s.client = server.Client()
	s.r1.admit = func(context.Context, string, string) error { calls.Add(1); return nil }
	s.r1.targets = func(_ context.Context, i entitlement.FeedIdentity) (string, error) {
		return server.URL + "/sub/" + i.Mode, nil
	}
	s.r1.snapshot = func(context.Context, string, string) (entitlement.FeedSnapshot, error) {
		return entitlement.FeedSnapshot{OwnerID: owner.String(), Revision: strings.Repeat("1", 64), ExpiresAt: now.Add(time.Hour),
			Identities: []entitlement.FeedIdentity{{Mode: "bypass", NativeEnabled: true}, {Mode: "ordinary", NativeEnabled: true}}}, nil
	}
	_, err = s.Response(t.Context(), token, headers)
	require.NoError(t, err)
	require.EqualValues(t, 2, calls.Load())
	outage.Store(true)
	_, err = s.Response(t.Context(), token, headers)
	require.NoError(t, err)
	require.EqualValues(t, 3, calls.Load(), "cache/final rechecks do not re-enroll the device")
}
